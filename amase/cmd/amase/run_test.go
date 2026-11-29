package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/demo"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/runtime"
)

func TestParseRun(t *testing.T) {
	base := []string{"--repo", "demo", "--task", "claude: fix A:B "}
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"missing repo", []string{"--task", "claude:test"}, "--repo is required"},
		{"missing task", []string{"--repo", "demo"}, "--task is required"},
		{"missing delimiter", []string{"--repo", "demo", "--task", "claude"}, "harness:prompt"},
		{"blank prompt", append(base, "--task=claude: "), "harness:prompt"},
		{"unknown harness", append(base, "--task=other:test"), "unknown harness"},
		{"codex", append(base, "--task=codex:test"), "harness not available in this build"},
		{"gemini", append(base, "--task=gemini:test"), "harness not available in this build"},
		{"acp", append(base, "--task=acp:test"), "harness not available in this build"},
		{"bad model", append(base, "--model=claude:"), "harness=model"},
		{"blank model", append(base, "--model=claude="), "harness=model"},
		{"unsupported model harness", append(base, "--model=codex=test"), "harness not available in this build"},
		{"invalid policy", append(base, "--policy=unknown"), "--policy must be standard"},
		{"invalid govern", append(base, "--govern=unknown"), "--govern must be"},
		{"bad approval timeout", append(base, "--approval-timeout=0s"), "must be positive"},
		{"bad run timeout", append(base, "--timeout=-1s"), "must be positive"},
		{"bad cap", append(base, "--max-usd=NaN"), "finite, non-negative"},
		{"negative cap", append(base, "--max-usd=-1"), "finite, non-negative"},
		{"trailing argument", append(base, "extra"), "unexpected argument"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseRun(tt.args, availableAdapters(), io.Discard); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("parse error = %v, want %q", err, tt.want)
			}
		})
	}
	opts, err := parseRun(base, availableAdapters(), io.Discard)
	if err != nil || opts.timeout != 30*time.Minute || opts.approvalTimeout != 10*time.Minute ||
		opts.policy.Policy != "standard" || opts.cleanup || opts.policy.AllowNetwork ||
		len(opts.tasks) != 1 || opts.tasks[0].MaxUSD != 0.50 || opts.tasks[0].Prompt != " fix A:B " {
		t.Fatalf("defaults = %+v, err = %v", opts, err)
	}
	registry := availableAdapters()
	registry[runtime.ACP] = runFakeAdapter{harness: runtime.ACP}
	opts, err = parseRun(append(base, "--task=gemini:finish", "--model=claude=model-a", "--model=acp=model-b",
		"--timeout=4m", "--approval-timeout=2m", "--max-usd=0.25", "--govern=off", "--allow-network", "--cleanup"),
		registry, io.Discard)
	if err != nil || opts.timeout != 4*time.Minute || opts.approvalTimeout != 2*time.Minute ||
		!opts.policy.AllowNetwork || !opts.cleanup || len(opts.tasks) != 2 {
		t.Fatalf("overrides = %+v, err = %v", opts, err)
	}
	if opts.tasks[0].Model != "model-a" || opts.tasks[1].Model != "model-b" ||
		opts.tasks[1].Harness != runtime.ACP || opts.tasks[1].Agent != "gemini" || opts.tasks[1].MaxUSD != 0.25 {
		t.Fatalf("tasks = %+v", opts.tasks)
	}
}

func TestRunDispatch(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"run", "--help"}, &stdout, &stderr); code != exitOK ||
		!strings.Contains(stdout.String(), "usage: amase run") || stderr.Len() != 0 {
		t.Fatalf("help exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	if code := run([]string{"run", "--repo", ".", "--task", "codex:test"}, &stdout, &stderr); code != exitUsage ||
		!strings.Contains(stderr.String(), "harness not available in this build") {
		t.Fatalf("unsupported harness exit=%d stderr=%s", code, &stderr)
	}
}

func TestRunTwoTasksAndVerifyReceipts(t *testing.T) {
	repo, layout := runDemo(t)
	entered := make(chan string, 2)
	both := make(chan struct{})
	var running atomic.Int32
	tasks := func(ctx context.Context, s *runFakeSession, prompt string) error {
		entered <- s.spec.Workdir
		if running.Add(1) == 2 {
			close(both)
		}
		select {
		case <-both:
		case <-ctx.Done():
			return ctx.Err()
		}
		switch s.spec.Harness {
		case runtime.Claude:
			if s.spec.Model != "fake-model" || s.spec.MaxUSD != 0.40 || prompt != "first" {
				return fmt.Errorf("unexpected Claude spec or prompt")
			}
			body, err := postRunHook(ctx, s.spec.HookURL, s.id, "PreToolUse", "duplicate")
			if err != nil || !strings.Contains(body, `"permissionDecision":"allow"`) {
				return fmt.Errorf("allow hook: %s: %v", body, err)
			}
			d := s.gate.Decide(ctx, runtime.ApprovalRequest{SessionID: s.id, CallID: "duplicate", Turn: 1,
				Tool: "Bash", Command: "echo check", Source: runtime.SourceCanUseTool})
			if d.Verdict != runtime.Allow {
				return fmt.Errorf("unexpected broker decision: %+v", d)
			}
			if _, err := postRunHook(ctx, s.spec.HookURL, s.id, "PostToolUse", "duplicate"); err != nil {
				return err
			}
		case runtime.Codex:
			for _, id := range []string{"approved", "declined", "eof", "after-eof"} {
				s.emit(runtime.Event{Kind: runtime.ToolCall, Tool: "customTool", CallID: id})
				d := s.gate.Decide(ctx, runtime.ApprovalRequest{
					SessionID: s.id, CallID: id, Turn: 1, Tool: "customTool", Source: runtime.SourceCodexRPC,
				})
				want, by := runtime.Deny, "human"
				switch id {
				case "approved":
					want = runtime.Allow
					s.emit(runtime.Event{Kind: runtime.ToolResult, CallID: id})
				case "eof", "after-eof":
					by = "timeout"
					if d.Reason != "no interactive approver (stdin closed)" {
						return fmt.Errorf("%s reason: %q", id, d.Reason)
					}
				}
				if d.Verdict != want || d.DecidedBy != by {
					return fmt.Errorf("%s: got %+v, want %s by %s", id, d, want, by)
				}
			}
			s.emit(runtime.Event{Kind: runtime.ToolCall, CallID: "ungated", Tool: "customTool"})
			s.emit(runtime.Event{Kind: runtime.ToolResult, CallID: "ungated"})
		}
		s.emit(runtime.Event{Kind: runtime.Text, Text: "first line\nsecond line\x1b[31m"})
		s.emit(runtime.Event{Kind: runtime.UsageEvent, Usage: &runtime.Usage{
			MessageID: s.id, Input: 7, Output: 3, CacheRead: 2, CacheWrite: 1,
		}})
		s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusOK})
		return nil
	}
	registry := map[runtime.Harness]runtime.Adapter{
		runtime.Claude: runFakeAdapter{harness: runtime.Claude, turn: tasks},
		runtime.Codex:  runFakeAdapter{harness: runtime.Codex, turn: tasks},
	}
	var stdout, stderr bytes.Buffer
	code := runWithDeps([]string{
		"--repo", repo, "--task", "claude:first", "--task", "codex:second",
		"--model", "claude=fake-model", "--max-usd", "0.40", "--cleanup", "--timeout", "30s", "--approval-timeout", "5s",
	}, &stdout, &stderr, runDeps{adapters: registry, stdin: strings.NewReader(" YES \nno\nyes")})
	if code != exitOK {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	verified, err := verifyLedger(layout)
	if err != nil || !verified.OK || verified.Records != 5 {
		t.Fatalf("verify = %+v, %v", verified, err)
	}
	for _, want := range []string{
		"claude: status=ok turns=1 tools requested=1 allowed=1 denied=0 human=0 ungated=0",
		"codex: status=ok turns=1 tools requested=5 allowed=1 denied=3 human=2 ungated=1",
		"tokens input=7 output=3 cache_read=2 cache_write=1 worktree=",
		"ApprovalResolved deny by timeout after-eof",
		"Ledger OK: receipts=5 (this run=5), chain tip " + verified.Tip,
		"Drops: low=0 critical=0 receipts=0 write_errors=0",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout missing %q\n%s", want, &stdout)
		}
	}
	if strings.Count(stdout.String(), " (removed)") != 2 || strings.Count(stderr.String(), "Approve ") != 3 {
		t.Errorf("cleanup or prompts missing: stdout=%s stderr=%s", &stdout, &stderr)
	}
	line := regexp.MustCompile(`(?m)^\d\d:\d\d:\d\d [a-f0-9]{8} AssistantText first line second line \[31m$`)
	if got := len(line.FindAllString(stdout.String(), -1)); got != 2 {
		t.Errorf("one-line event output count=%d, stdout=%s", got, &stdout)
	}
	a, b := <-entered, <-entered
	if a == b {
		t.Fatal("tasks used the same worktree")
	}
	for _, path := range []string{a, b} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("worktree %q should be removed, stat err=%v", path, err)
		}
	}
}

func TestRunInterruptsThenCancels(t *testing.T) {
	repo, _ := runDemo(t)
	started, interrupted := make(chan struct{}, 2), make(chan struct{}, 2)
	signals := make(chan os.Signal, 2)
	adapter := runFakeAdapter{
		harness: runtime.Claude,
		turn: func(ctx context.Context, _ *runFakeSession, _ string) error {
			started <- struct{}{}
			<-ctx.Done()
			return nil
		},
		interrupt: func() error {
			interrupted <- struct{}{}
			return nil
		},
	}
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runWithDeps([]string{"--repo", repo, "--task", "claude:first", "--task", "claude:second", "--timeout", "30s"},
			&stdout, &stderr, runDeps{adapters: map[runtime.Harness]runtime.Adapter{runtime.Claude: adapter}, signals: signals})
	}()
	waitForRunSignal(t, started)
	waitForRunSignal(t, started)
	signals <- os.Interrupt
	waitForRunSignal(t, interrupted)
	waitForRunSignal(t, interrupted)
	select {
	case code := <-done:
		t.Fatalf("first signal canceled the run, exit=%d", code)
	default:
	}
	signals <- os.Interrupt
	select {
	case code := <-done:
		if code != exitCheck || strings.Count(stdout.String(), "status=interrupted") != 2 ||
			!strings.Contains(stdout.String(), "Ledger OK") || strings.Contains(stdout.String(), " (removed)") {
			t.Fatalf("exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("second interrupt did not cancel")
	}
}

func waitForRunSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for scripted task")
	}
}

func runDemo(t *testing.T) (string, paths.Layout) {
	t.Helper()
	root := t.TempDir()
	layout := paths.Layout{Root: filepath.Join(root, "state")}
	t.Setenv("AMASE_HOME", layout.Root)
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	repo := filepath.Join(root, "demo")
	if _, err := demo.Create(ctx, repo, layout.NoHooks()); err != nil {
		t.Fatal(err)
	}
	return repo, layout
}

type runFakeAdapter struct {
	harness   runtime.Harness
	turn      func(context.Context, *runFakeSession, string) error
	interrupt func() error
}

func (a runFakeAdapter) Harness() runtime.Harness { return a.harness }

func (a runFakeAdapter) Start(_ context.Context, spec runtime.SessionSpec, gate runtime.Gate) (runtime.Session, error) {
	ctx, cancel := context.WithCancel(context.Background())
	return &runFakeSession{
		id: "fake-" + spec.TaskID, spec: spec, gate: gate, ctx: ctx, cancel: cancel,
		events: make(chan runtime.Event, 32), adapter: a,
	}, nil
}

type runFakeSession struct {
	id      string
	spec    runtime.SessionSpec
	gate    runtime.Gate
	ctx     context.Context
	cancel  context.CancelFunc
	events  chan runtime.Event
	adapter runFakeAdapter
	worker  sync.WaitGroup
}

func (s *runFakeSession) ID() string                   { return s.id }
func (s *runFakeSession) ProviderID() string           { return "provider-" + s.id }
func (s *runFakeSession) Events() <-chan runtime.Event { return s.events }

func (s *runFakeSession) SendTurn(_ context.Context, prompt string) (int, error) {
	s.worker.Add(1)
	go func() {
		defer s.worker.Done()
		if err := s.adapter.turn(s.ctx, s, prompt); err != nil {
			s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusError, Text: err.Error()})
		}
	}()
	return 1, nil
}

func (s *runFakeSession) emit(ev runtime.Event) {
	ev.Turn = 1
	select {
	case s.events <- ev:
	case <-s.ctx.Done():
	}
}

func (s *runFakeSession) Interrupt(context.Context) error {
	if s.adapter.interrupt != nil {
		return s.adapter.interrupt()
	}
	return nil
}

func (s *runFakeSession) Close(context.Context) error {
	s.cancel()
	s.worker.Wait()
	close(s.events)
	return nil
}
