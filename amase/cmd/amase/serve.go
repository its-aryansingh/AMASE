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
	if err := fs.Parse(args); err != nil {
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

	d, err := newDaemon(daemonOptions{
		Policy: opts.policy, ApprovalTimeout: opts.approvalTimeout, Adapters: deps.adapters,
	})
	if err != nil {
		listener.Close()
		warn("%s", runLine(err.Error()))
		return exitCheck
	}
	closeDaemon := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), daemonShutdownTimeout)
		defer cancel()
		return d.Close(ctx)
	}

	repos, err := registerServeRepos(d, opts.repos)
	if err != nil {
		listener.Close()
		warn("%s", runLine(err.Error()))
		if closeErr := closeDaemon(); closeErr != nil {
			warn("%s", runLine(closeErr.Error()))
		}
		return exitUsage
	}

	handler, err := api.New(api.Options{
		Store:    d.Store,
		Commands: &workspaceCommands{manager: d.Workspace, broker: d.Broker, git: d.Git, journal: d.Store},
		Verify:   func(context.Context) (api.AuditResult, error) { return auditLedger(d.Layout) },
		UI:       ui,
		Token:    token,
		Addr:     listener.Addr().String(),
		Repos:    repos,
		Version:  version,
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
	ctx, cancel := context.WithTimeout(context.Background(), daemonShutdownTimeout)
	go func() {
		select {
		case <-deps.signals:
			cancel()
		case <-ctx.Done():
		}
	}()
	if err := srv.Shutdown(ctx); err != nil {
		srv.Close()
	}
	if err := d.Close(ctx); err != nil {
		warn("%s", runLine(err.Error()))
		code = exitCheck
	}
	cancel()

	if d.Store.State().Daemon.Running {
		log("Ledger UNVERIFIED (journal did not finish closing)")
		return exitCheck
	}
	res, err := auditLedger(d.Layout)
	switch {
	case err != nil:
		log("Ledger BROKEN: %s", runLine(err.Error()))
		return exitCheck
	case !res.OK:
		log("Ledger BROKEN: %s", runLine(res.Error))
		return exitCheck
	default:
		log("Ledger OK: receipts=%d, chain tip %s", res.Records, res.Tip)
		return code
	}
}

// registerServeRepos fixes the set of repositories the API may target for
// this boot, keyed by repository id and resolved to each worktree top level.
func registerServeRepos(d *daemon, dirs []string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	committed, stop := d.Store.Subscribe(d.Store.LastSeq())
	defer stop()
	repos := make(map[string]string, len(dirs))
	for _, dir := range dirs {
		top, err := d.Git.Toplevel(ctx, dir)
		if err != nil {
			return nil, fmt.Errorf("--repo %s: %w", dir, err)
		}
		id, err := d.Workspace.RegisterRepo(ctx, top)
		if err != nil {
			return nil, fmt.Errorf("--repo %s: %w", dir, err)
		}
		repos[id] = top
	}
	// RepoRegistered is journaled asynchronously; announcing the sign-in URL
	// before it commits would let the UI's first /api/state show no repos.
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
			return repos, nil
		}
		select {
		case _, ok := <-committed:
			if !ok {
				return nil, errors.New("event journal closed while registering repositories")
			}
		case <-ctx.Done():
			return nil, fmt.Errorf("register repositories: %w", ctx.Err())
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
// appending to it.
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
