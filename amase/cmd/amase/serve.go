package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/its-aryansingh/amase/internal/api"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/web"
	"github.com/its-aryansingh/toolgate/ledger"
)

const defaultServeAddr = "127.0.0.1:7357"

type serveOptions struct {
	repos           []string
	addr            string
	policy          policy.Workspace
	approvalTimeout time.Duration
	otel            otelOptions
}

type serveDeps struct {
	signals  <-chan os.Signal
	adapters map[runtime.Harness]runtime.Adapter
	ui       fs.FS               // nil serves the embedded build
	ready    func(signIn string) // called once the listener accepts requests
}

func parseServe(args []string, help io.Writer) (serveOptions, error) {
	var opts serveOptions
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Func("repo", "git repository tasks may target (repeatable)", func(s string) error {
		if strings.TrimSpace(s) == "" {
			return errors.New("--repo cannot be empty")
		}
		opts.repos = append(opts.repos, s)
		return nil
	})
	fs.StringVar(&opts.addr, "addr", defaultServeAddr, "loopback address for the API and web UI (port 0 picks a free port)")
	fs.StringVar(&opts.policy.Policy, "policy", "standard", "tool policy")
	fs.BoolVar(&opts.policy.AllowNetwork, "allow-network", false, "allow network access under the tool policy")
	fs.DurationVar(&opts.approvalTimeout, "approval-timeout", 10*time.Minute, "time allowed to answer a prompt")
	fs.Usage = func() {
		fmt.Fprintln(help, "usage: amase serve --repo <dir> [--repo <dir> ...] [flags]")
		fs.SetOutput(help)
		fs.PrintDefaults()
	}
	if err := opts.otel.parseFlags(fs, args); err != nil {
		return opts, err
	}
	switch {
	case fs.NArg() != 0:
		return opts, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case len(opts.repos) == 0:
		return opts, errors.New("at least one --repo is required")
	case opts.policy.Policy != "standard":
		return opts, errors.New("--policy must be standard")
	case opts.approvalTimeout <= 0:
		return opts, errors.New("--approval-timeout must be positive")
	}
	host, port, err := net.SplitHostPort(opts.addr)
	if err != nil {
		return opts, fmt.Errorf("--addr must be host:port: %v", err)
	}
	// The API's Host and Origin allowlists only admit 127.0.0.1 and localhost,
	// so a wider bind would expose the port without serving anyone on it.
	if host != "127.0.0.1" && !strings.EqualFold(host, "localhost") {
		return opts, fmt.Errorf("--addr must use 127.0.0.1 or localhost, not %q", host)
	}
	opts.addr = net.JoinHostPort("127.0.0.1", port)
	return opts, nil
}

func cmdServe(args []string, stdout, stderr io.Writer) int {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)
	return serveWithDeps(args, stdout, stderr, serveDeps{signals: signals})
}

func serveWithDeps(args []string, stdout, stderr io.Writer, deps serveDeps) int {
	opts, err := parseServe(args, stdout)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "amase serve: %v\n", err)
		return exitUsage
	}
	var outputMu sync.Mutex
	printLine := func(w io.Writer, format string, args ...any) {
		outputMu.Lock()
		defer outputMu.Unlock()
		fmt.Fprintf(w, format+"\n", args...)
	}
	log := func(f string, args ...any) { printLine(stdout, f, args...) }
	warn := func(f string, args ...any) { printLine(stderr, "amase serve: "+f, args...) }

	ui := deps.ui
	if ui == nil {
		if ui, err = web.Dist(); err != nil {
			warn("%s", runLine(err.Error()))
			return exitCheck
		}
	}
	token, err := newServeToken()
	if err != nil {
		warn("%s", runLine(err.Error()))
		return exitCheck
	}
	listener, err := net.Listen("tcp4", opts.addr)
	if err != nil {
		warn("listen: %s", runLine(err.Error()))
		return exitUsage
	}

	adapters, probe := deps.adapters, probeHarness
	if adapters == nil {
		adapters = availableAdapters()
	} else {
		// In-process adapters supplied by tests do not use CLI binaries.
		probe = func(api.Harness, runtime.Adapter) (string, string) { return "", "" }
	}
	d, err := opts.otel.openDaemon(daemonOptions{
		Policy: opts.policy, ApprovalTimeout: opts.approvalTimeout, Adapters: adapters,
	}, &stdout, stderr, warn)
	if err != nil {
		listener.Close()
		warn("%s", runLine(err.Error()))
		if errors.Is(err, errOTelStartup) {
			return exitUsage
		}
		return exitCheck
	}
	reportRecovery(d.daemon, log, warn)
	closeDaemon := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), daemonShutdownTimeout)
		defer cancel()
		return d.Close(ctx)
	}

	repos, interrupted, err := registerServeRepos(d.daemon, opts.repos, deps.signals)
	if interrupted || err != nil {
		listener.Close()
		code := exitOK
		if err != nil && !interrupted {
			warn("%s", runLine(err.Error()))
			code = exitUsage
		}
		if closeErr := closeDaemon(); closeErr != nil {
			warn("%s", runLine(closeErr.Error()))
			code = exitCheck
		}
		return code
	}

	harnesses := harnessCatalog(adapters, probe)
	handler, err := api.New(api.Options{
		Store:     d.Store,
		Commands:  &workspaceCommands{manager: d.Workspace, broker: d.Broker, git: d.Git, journal: d.Store, harnesses: harnesses},
		Verify:    func(context.Context) (api.AuditResult, error) { return auditLedger(d.Layout) },
		Harnesses: func() []api.Harness { return harnesses },
		Issues:    newIssueResolver(exec.LookPath, runCLI),
		UI:        ui,
		Token:     token,
		Addr:      listener.Addr().String(),
		Repos:     repos,
		Version:   version,
	})
	if err != nil {
		listener.Close()
		warn("%s", runLine(err.Error()))
		if closeErr := closeDaemon(); closeErr != nil {
			warn("%s", runLine(closeErr.Error()))
		}
		return exitCheck
	}

	// SSE streams only end when their request context does; Shutdown alone
	// would wait on every open browser tab until the timeout.
	requests, endRequests := context.WithCancel(context.Background())
	defer endRequests()
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return requests },
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()

	signIn := "http://" + listener.Addr().String() + "/?t=" + token
	log("AMASE %s serving %d repo(s); state in %s", version, len(repos), d.Layout.Root)
	log("Open %s", signIn)
	log("Press Ctrl+C to stop.")
	if deps.ready != nil {
		deps.ready(signIn)
	}

	code := exitOK
	select {
	case <-deps.signals:
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			warn("serve: %s", runLine(err.Error()))
			code = exitCheck
		}
	}
	log("Stopping: settling approvals and draining sessions...")
	endRequests()
	// HTTP draining gets its own short budget, and a second Ctrl+C only forces
	// it closed: daemon finalization must still close every session.
	httpCtx, httpCancel := context.WithTimeout(context.Background(), 5*time.Second)
	forced := make(chan struct{})
	go func() {
		defer close(forced)
		select {
		case <-deps.signals:
			httpCancel()
		case <-httpCtx.Done():
		}
	}()
	if err := srv.Shutdown(httpCtx); err != nil {
		warn("stop HTTP: %s", runLine(err.Error()))
		srv.Close()
	}
	httpCancel()
	<-forced
	if err := closeDaemon(); err != nil {
		warn("%s", runLine(err.Error()))
		log("Ledger UNVERIFIED (journal did not finish closing)")
		return exitCheck
	}
	return finalAudit(d.Layout, d.Store.Stats().Receipts, log, code)
}

// finalAudit is the strict post-close check: unlike the live auditLedger it
// treats a torn tail as damage, and a chain shorter than this boot's
// committed receipts as truncation.
func finalAudit(layout paths.Layout, bootReceipts int64, log func(string, ...any), code int) int {
	data, err := os.ReadFile(layout.Receipts())
	switch {
	case errors.Is(err, fs.ErrNotExist) && bootReceipts == 0:
		log("Ledger OK: no receipts")
		return code
	case err != nil:
		log("Ledger BROKEN: %s", runLine(err.Error()))
		return exitCheck
	case len(data) > 0 && data[len(data)-1] != '\n':
		log("Ledger BROKEN: the last record is incomplete")
		return exitCheck
	}
	verified, err := ledger.Verify(bytes.NewReader(data))
	switch {
	case err != nil:
		log("Ledger BROKEN: %s", runLine(err.Error()))
		return exitCheck
	case !verified.OK:
		log("Ledger BROKEN at record %d: %s", verified.BreakAt, runLine(verified.BreakWhy))
		return exitCheck
	case int64(verified.Records) < bootReceipts:
		log("Ledger BROKEN: %d records on disk, %d committed this boot", verified.Records, bootReceipts)
		return exitCheck
	default:
		log("Ledger OK: receipts=%d (this boot=%d), chain tip %s", verified.Records, bootReceipts, verified.Tip)
		return code
	}
}

// registerServeRepos fixes the set of repositories the API may target for
// this boot, keyed by repository id and resolved to each worktree top level.
// An interrupt during registration reports interrupted instead of an error.
func registerServeRepos(d *daemon, dirs []string, signals <-chan os.Signal) (_ map[string]string, interrupted bool, _ error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stopped := make(chan struct{})
	watched := make(chan bool, 1)
	go func() {
		select {
		case <-signals:
			cancel()
			watched <- true
		case <-stopped:
			watched <- false
		}
	}()
	defer func() {
		close(stopped)
		if <-watched {
			interrupted = true
		}
	}()

	committed, stop := d.Store.Subscribe(d.Store.LastSeq())
	defer stop()
	repos := make(map[string]string, len(dirs))
	for _, dir := range dirs {
		top, err := d.Git.Toplevel(ctx, dir)
		if err != nil {
			return nil, false, fmt.Errorf("--repo %s: %w", dir, err)
		}
		id, err := d.Workspace.RegisterRepo(ctx, top)
		if err != nil {
			return nil, false, fmt.Errorf("--repo %s: %w", dir, err)
		}
		repos[id] = top
	}
	// RepoRegistered is journaled asynchronously; announcing the sign-in URL
	// before it commits would let the UI's first /api/state show no repos.
	// A failed append wakes no subscriber, so the tick re-checks write errors.
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		state := d.Store.State()
		missing := false
		for id := range repos {
			if _, ok := state.Repos[id]; !ok {
				missing = true
				break
			}
		}
		if !missing {
			return repos, false, nil
		}
		if stats := d.Store.Stats(); stats.WriteErrors > 0 || stats.OverflowCritical > 0 {
			return nil, false, errors.New("the event journal failed to record repository registration")
		}
		select {
		case _, ok := <-committed:
			if !ok {
				return nil, false, errors.New("event journal closed while registering repositories")
			}
		case <-tick.C:
		case <-ctx.Done():
			return nil, false, fmt.Errorf("register repositories: %w", ctx.Err())
		}
	}
}

func newServeToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// auditLedger verifies the receipt chain while the daemon may still be
// appending to it. Shutdown uses the strict verifyLedger instead.
func auditLedger(layout paths.Layout) (api.AuditResult, error) {
	data, err := os.ReadFile(layout.Receipts())
	if errors.Is(err, fs.ErrNotExist) {
		return api.AuditResult{OK: true}, nil
	}
	if err != nil {
		return api.AuditResult{}, err
	}
	// A record still being appended has no trailing newline yet; it belongs
	// to the next verification, not to a broken chain.
	data = data[:bytes.LastIndexByte(data, '\n')+1]
	res, err := ledger.Verify(bytes.NewReader(data))
	if err != nil {
		return api.AuditResult{}, err
	}
	out := api.AuditResult{OK: res.OK, Records: res.Records, Tip: res.Tip}
	if !res.OK {
		out.Error = fmt.Sprintf("record %d: %s", res.BreakAt, res.BreakWhy)
	}
	return out, nil
}
