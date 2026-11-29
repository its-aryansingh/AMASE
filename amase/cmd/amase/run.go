package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
	"github.com/its-aryansingh/amase/internal/workspace"
)

type runOptions struct {
	repo            string
	tasks           []workspace.TaskSpec
	policy          policy.Workspace
	timeout         time.Duration
	approvalTimeout time.Duration
	cleanup         bool
	otel            otelOptions
}

func parseRun(args []string, adapters map[runtime.Harness]runtime.Adapter, help io.Writer) (runOptions, error) {
	var opts runOptions
	var tasks, models []string
	var govern string
	var maxUSD float64
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.repo, "repo", "", "path to the git repository")
	fs.Func("task", "harness:prompt (repeatable)", func(s string) error { tasks = append(tasks, s); return nil })
	fs.Func("model", "harness=model override (repeatable)", func(s string) error { models = append(models, s); return nil })
	fs.StringVar(&opts.policy.Policy, "policy", "standard", "tool policy")
	fs.StringVar(&govern, "govern", "shadow", "governor mode (off, shadow, nudge; reserved)")
	fs.DurationVar(&opts.approvalTimeout, "approval-timeout", 10*time.Minute, "time allowed to answer a prompt")
	fs.Float64Var(&maxUSD, "max-usd", 0.50, "per-task spending cap where supported")
	fs.DurationVar(&opts.timeout, "timeout", 30*time.Minute, "maximum run duration")
	fs.BoolVar(&opts.policy.AllowNetwork, "allow-network", false, "allow network access under the tool policy")
	fs.BoolVar(&opts.cleanup, "cleanup", false, "remove task worktrees when done")
	fs.Usage = func() {
		fmt.Fprintln(help, "usage: amase run --repo <dir> --task <harness>:<prompt> [--task ...] [flags]")
		fs.SetOutput(help)
		fs.PrintDefaults()
	}
	if err := opts.otel.parseFlags(fs, args); err != nil {
		return opts, err
	}
	switch {
	case fs.NArg() != 0:
		return opts, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case strings.TrimSpace(opts.repo) == "":
		return opts, errors.New("--repo is required")
	case len(tasks) == 0:
		return opts, errors.New("at least one --task is required")
	case opts.policy.Policy != "standard":
		return opts, errors.New("--policy must be standard")
	case govern != "off" && govern != "shadow" && govern != "nudge":
		return opts, errors.New("--govern must be off, shadow, or nudge")
	case opts.timeout <= 0 || opts.approvalTimeout <= 0:
		return opts, errors.New("--timeout and --approval-timeout must be positive")
	case maxUSD < 0 || math.IsNaN(maxUSD) || math.IsInf(maxUSD, 0):
		return opts, errors.New("--max-usd must be a finite, non-negative number")
	}

	overrides := make(map[runtime.Harness]string, len(models))
	for _, spec := range models {
		name, model, ok := strings.Cut(spec, "=")
		if !ok || strings.TrimSpace(model) == "" {
			return opts, errors.New("--model expects harness=model")
		}
		harness, _, err := runHarness(name, adapters)
		if err != nil {
			return opts, err
		}
		overrides[harness] = strings.TrimSpace(model)
	}
	for _, spec := range tasks {
		name, prompt, ok := strings.Cut(spec, ":")
		if !ok || strings.TrimSpace(prompt) == "" {
			return opts, errors.New("--task expects harness:prompt")
		}
		harness, agent, err := runHarness(name, adapters)
		if err != nil {
			return opts, err
		}
		opts.tasks = append(opts.tasks, workspace.TaskSpec{
			Repo: opts.repo, Harness: harness, Agent: agent, Prompt: prompt,
			Model: overrides[harness], MaxUSD: maxUSD,
		})
	}
	return opts, nil
}

func runHarness(name string, adapters map[runtime.Harness]runtime.Adapter) (runtime.Harness, string, error) {
	harness, agent := runtime.Harness(name), ""
	switch harness {
	case runtime.Claude, runtime.Codex:
	case "gemini", runtime.ACP:
		harness, agent = runtime.ACP, "gemini"
	default:
		return "", "", fmt.Errorf("unknown harness %q (expected claude, codex, or gemini)", name)
	}
	if adapters[harness] == nil {
		return "", "", fmt.Errorf("%q: harness not available in this build", name)
	}
	return harness, agent, nil
}

type runDeps struct {
	stdin    io.Reader
	signals  <-chan os.Signal
	adapters map[runtime.Harness]runtime.Adapter
}

func cmdRun(args []string, stdout, stderr io.Writer) int {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)
	return runWithDeps(args, stdout, stderr, runDeps{stdin: os.Stdin, signals: signals})
}

func runWithDeps(args []string, stdout, stderr io.Writer, deps runDeps) int {
	adapters := deps.adapters
	if adapters == nil {
		adapters = availableAdapters()
	}
	opts, err := parseRun(args, adapters, stdout)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "amase run: %v\n", err)
		return exitUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), opts.timeout)
	defer cancel()
	var outputMu sync.Mutex
	printLine := func(w io.Writer, format string, args ...any) {
		outputMu.Lock()
		defer outputMu.Unlock()
		fmt.Fprintf(w, format+"\n", args...)
	}
	log := func(f string, args ...any) { printLine(stdout, f, args...) }
	warn := func(f string, args ...any) { printLine(stderr, f, args...) }
	interrupt := make(chan struct{})
	go watchRunSignals(ctx, deps.signals, interrupt, cancel)

	prompter := runPrompter{input: deps.stdin, ready: make(chan struct{}, 1), print: warn}
	d, err := opts.otel.openDaemon(daemonOptions{
		Policy: opts.policy, ApprovalTimeout: opts.approvalTimeout,
		Notify: prompter.enqueue, Adapters: adapters,
	}, &stdout, stderr, warn)
	if err != nil {
		warn("amase run: %s", runLine(err.Error()))
		if errors.Is(err, errOTelStartup) {
			return exitUsage
		}
		return exitCheck
	}
	reportRecovery(d.daemon, log, func(f string, args ...any) { warn("amase run: "+f, args...) })

	events, stopEvents := d.Store.Subscribe(d.Store.LastSeq())
	defer stopEvents()
	auditDone := make(chan runAudit, 1)
	go func() { auditDone <- logRunEvents(events, log) }()
	promptCtx, stopPrompts := context.WithCancel(ctx)
	promptsDone := make(chan struct{})
	go func() {
		defer close(promptsDone)
		prompter.run(promptCtx, d.Broker)
	}()

	code := exitOK
	var tasks []runTaskResult
	if _, err := d.Workspace.RegisterRepo(ctx, opts.repo); err != nil {
		warn("amase run: %s", runLine(err.Error()))
		code = exitUsage
		if ctx.Err() != nil {
			code = exitCheck
		}
	} else {
		tasks = runTasks(ctx, d.Workspace, opts, interrupt)
	}

	stopPrompts()
	<-promptsDone
	closeCtx, finishClose := context.WithTimeout(context.Background(), daemonShutdownTimeout)
	closeErr := d.Close(closeCtx)
	if closeErr != nil {
		warn("amase run: %s", runLine(closeErr.Error()))
		code = exitCheck
	}
	var audit runAudit
	drained := true
	select {
	case audit = <-auditDone:
	case <-closeCtx.Done():
		drained = false
		stopEvents()
		audit = <-auditDone
	}
	finishClose()

	state := d.Store.State()
	for _, task := range tasks {
		task.print(log, state.Tasks[task.info.ID], audit[task.info.ID])
		if task.err != nil || task.turn.Status != runtime.StatusOK {
			code = exitCheck
		}
	}
	stats := d.Store.Stats()
	log("Drops: low=%d critical=%d receipts=%d write_errors=%d",
		stats.DroppedLow, stats.OverflowCritical, stats.DroppedReceipts, stats.WriteErrors)
	if !drained || state.Daemon.Running {
		log("Ledger UNVERIFIED (journal did not finish closing)")
		return exitCheck
	}
	verified, err := verifyLedger(d.Layout)
	switch {
	case err != nil:
		log("Ledger BROKEN: %s", runLine(err.Error()))
		return exitCheck
	case !verified.OK:
		log("Ledger BROKEN at record %d: %s", verified.BreakAt, runLine(verified.BreakWhy))
		return exitCheck
	default:
		log("Ledger OK: receipts=%d (this run=%d), chain tip %s", verified.Records, stats.Receipts, verified.Tip)
		return code
	}
}

func watchRunSignals(ctx context.Context, signals <-chan os.Signal, interrupt chan<- struct{}, cancel context.CancelFunc) {
	select {
	case _, ok := <-signals:
		if !ok {
			return
		}
		close(interrupt)
	case <-ctx.Done():
		return
	}
	select {
	case _, ok := <-signals:
		if ok {
			cancel()
		}
	case <-ctx.Done():
	}
}

type runTaskResult struct {
	index int
	spec  workspace.TaskSpec
	info  workspace.TaskInfo
	turn  workspace.TurnResult
	err   error
}

func runTasks(ctx context.Context, ws *workspace.Manager, opts runOptions, interrupt <-chan struct{}) []runTaskResult {
	results := make(chan runTaskResult, len(opts.tasks))
	for i, spec := range opts.tasks {
		go func() {
			result := runTaskResult{index: i, spec: spec}
			result.info, result.err = ws.CreateTask(ctx, spec)
			if result.err == nil {
				result.turn, result.err = waitRunTurn(ctx, ws, result.info.ID, interrupt)
				if opts.cleanup {
					cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), daemonShutdownTimeout)
					result.err = errors.Join(result.err, ws.CloseTask(cleanup, result.info.ID, true))
					cancel()
				}
			}
			results <- result
		}()
	}
	ordered := make([]runTaskResult, len(opts.tasks))
	for range ordered {
		result := <-results
		ordered[result.index] = result
	}
	return ordered
}

func waitRunTurn(ctx context.Context, ws *workspace.Manager, id string, interrupt <-chan struct{}) (workspace.TurnResult, error) {
	type outcome struct {
		turn workspace.TurnResult
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := ws.WaitTurn(ctx, id, 1)
		done <- outcome{result, err}
	}()
	select {
	case result := <-done:
		return result.turn, result.err
	case <-interrupt:
		interruptCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := ws.Interrupt(interruptCtx, id)
		cancel()
		result := <-done
		if err != nil && result.turn.Status != runtime.StatusOK {
			result.err = errors.Join(result.err, fmt.Errorf("interrupt: %w", err))
		}
		return result.turn, result.err
	}
}

type runPrompter struct {
	input io.Reader
	ready chan struct{}
	print func(string, ...any)
}

// The broker owns the queue. Coalescing wakeups keeps its notification path
// non-blocking even while a person is reading a prompt.
func (p runPrompter) enqueue(broker.Pending) {
	select {
	case p.ready <- struct{}{}:
	default:
	}
}

func (p runPrompter) run(ctx context.Context, b *broker.Broker) {
	var reader *bufio.Reader
	if p.input != nil {
		reader = bufio.NewReader(p.input)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.ready:
		}
		for ctx.Err() == nil {
			pending := b.Pending()
			if len(pending) == 0 {
				break
			}
			a := pending[0]
			var allow bool
			by, reason := "timeout", "no interactive approver (stdin closed)"
			if reader != nil {
				p.print("Approve %s %s? [y/N] command=%q reason=%q",
					shortTask(a.Task), runLine(a.Tool), a.Command, a.Reason)
				// A terminal read can block past command cancellation. Only one
				// read may be outstanding, and it never writes or resolves approvals.
				type answer struct {
					line string
					err  error
				}
				response := make(chan answer, 1)
				go func(r *bufio.Reader) {
					line, err := r.ReadString('\n')
					response <- answer{line, err}
				}(reader)
				select {
				case <-ctx.Done():
					return
				case reply := <-response:
					if reply.err != nil {
						reader = nil
					}
					if reply.err == nil {
						by, reason = "human", "denied on stdin"
						switch strings.ToLower(strings.TrimSpace(reply.line)) {
						case "y", "yes":
							allow, reason = true, "approved on stdin"
						}
					}
				}
			}
			if err := b.Resolve(a.ID, allow, reason, by); err != nil && !errors.Is(err, broker.ErrUnknownApproval) {
				p.print("amase run: %s", runLine(err.Error()))
			}
		}
	}
}

type runCall struct {
	gated, completed, allowed, denied, human bool
}

type runAudit map[string]map[string]runCall

// Event details use a small projection so tool inputs and outputs are not
// copied to the terminal. Only committed events contribute to the audit.
type runEventData struct {
	CallID                                                                        string `json:"call_id"`
	StopReason                                                                    string `json:"stop_reason"`
	Tool, Path, Harness, Verdict, Decision, By, Text, Status, Reason, Phase, Kind string
}

func logRunEvents(events <-chan store.Committed, print func(string, ...any)) runAudit {
	audit := make(runAudit)
	for record := range events {
		e := record.Env
		var d runEventData
		_ = e.Decode(&d)
		detail := ""
		switch e.Type {
		case event.ToolRequested, event.ApprovalRequested:
			detail = d.Tool + " " + d.CallID
		case event.PolicyDecided:
			detail = d.Verdict + " " + d.CallID
		case event.ApprovalResolved:
			detail = d.Decision + " by " + d.By + " " + d.CallID
		case event.ToolCompleted:
			detail = d.CallID
		case event.TurnCompleted:
			detail = d.Status + " " + d.StopReason
		default:
			detail = strings.Join([]string{d.Harness, d.Path, d.Text, d.Reason, d.Phase, d.Kind}, " ")
		}
		print("%s %s %s %s", record.TS.Local().Format("15:04:05"), shortTask(e.Task), e.Type, runLine(event.Clip(detail, 240)))
		if e.Task == "" || d.CallID == "" {
			continue
		}
		switch e.Type {
		case event.ToolRequested, event.PolicyDecided, event.ApprovalRequested, event.ApprovalResolved, event.ToolCompleted:
			if audit[e.Task] == nil {
				audit[e.Task] = make(map[string]runCall)
			}
			c := audit[e.Task][d.CallID]
			c.completed = c.completed || e.Type == event.ToolCompleted
			c.gated = c.gated || e.Type == event.PolicyDecided || e.Type == event.ApprovalRequested || e.Type == event.ApprovalResolved
			c.allowed = c.allowed || d.Verdict == string(runtime.Allow) || d.Decision == string(runtime.Allow)
			c.denied = c.denied || d.Verdict == string(runtime.Deny) || d.Decision == string(runtime.Deny)
			c.human = c.human || d.By == "human"
			audit[e.Task][d.CallID] = c
		}
	}
	return audit
}

func (r runTaskResult) print(print func(string, ...any), task *store.Task, calls map[string]runCall) {
	status := r.turn.Status
	if r.err != nil || status == "" {
		status = runtime.StatusError
		if errors.Is(r.err, context.Canceled) || r.turn.Status == runtime.StatusInterrupted {
			status = runtime.StatusInterrupted
		}
	}
	var allowed, denied, human, ungated, turns int
	for _, c := range calls {
		if c.denied {
			denied++
		} else if c.allowed {
			allowed++
		}
		if c.human {
			human++
		}
		if c.completed && !c.gated {
			ungated++
		}
	}
	var usage store.Usage
	worktree := r.info.Worktree.Path
	if task != nil {
		turns, usage = len(task.Turns), task.Usage
		if task.Removed {
			worktree += " (removed)"
		}
	}
	if worktree == "" {
		worktree = "-"
	}
	detail := r.turn.Error
	if r.err != nil {
		if detail == "" {
			detail = r.err.Error()
		} else {
			detail += "; " + r.err.Error()
		}
	}
	print("Task %d %s %s: status=%s turns=%d tools requested=%d allowed=%d denied=%d human=%d ungated=%d",
		r.index+1, shortTask(r.info.ID), r.spec.Harness, status, turns, len(calls), allowed, denied, human, ungated)
	print("  tokens input=%d output=%d cache_read=%d cache_write=%d worktree=%s",
		usage.Input, usage.Output, usage.CacheRead, usage.CacheWrite, runLine(worktree))
	if detail != "" {
		print("  %s", runLine(detail))
	}
}

func shortTask(id string) string {
	if id == "" {
		return "-"
	}
	// The suffix is random. The leading eight characters share a timestamp.
	return id[max(0, len(id)-8):]
}

func runLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}
