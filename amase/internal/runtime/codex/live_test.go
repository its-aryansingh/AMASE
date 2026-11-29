package codex

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/demo"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
)

func TestLiveDemoCommandApproval(t *testing.T) {
	if os.Getenv("AMASE_LIVE") != "1" {
		t.Skip("set AMASE_LIVE=1 to use Codex quota in an amase demo repository")
	}
	// Codex has no per-turn dollar cap in this protocol. Bound the smoke
	// test to one low-effort turn, one read-only command and 90 seconds.
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	root := t.TempDir()
	noHooks := filepath.Join(root, "nohooks")
	if err := os.Mkdir(noHooks, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "demo")
	if _, err := demo.Create(ctx, repo, noHooks); err != nil {
		t.Fatal(err)
	}
	const command = "git status --short"
	engine := policy.NewEngine()
	ws := policy.Workspace{Root: repo, Policy: "strict"}
	var approved atomic.Int32
	gate := gateFunc(func(_ context.Context, req runtime.ApprovalRequest) runtime.Decision {
		decision := engine.Decide(req, ws)
		if req.Tool != "commandExecution" || req.Command != command {
			return runtime.Decision{Verdict: runtime.Deny, Reason: "the live test only permits git status --short"}
		}
		if decision.Verdict == runtime.Allow {
			approved.Add(1)
		}
		return decision
	})
	a := &Adapter{Model: "gpt-6.1-sol", Effort: "low"}
	s, err := a.StartSession(ctx, runtime.SessionSpec{Harness: runtime.Codex, Workdir: repo}, gate)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	prompt := "Run exactly this read-only shell command: " + command +
		"\nThen say whether the repository is clean. Do not run other commands or edit files."
	if _, err := s.SendTurn(ctx, prompt); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case ev, ok := <-s.Events():
			if !ok {
				t.Fatalf("events closed during the live turn: %s", s.Stderr())
			}
			if ev.Kind == runtime.TurnCompleted {
				if ev.Status != runtime.StatusOK || approved.Load() < 1 {
					t.Fatalf("turn status=%s text=%q, toolgate approvals=%d", ev.Status, ev.Text, approved.Load())
				}
				if err := s.Close(ctx); err != nil {
					t.Fatal(err)
				}
				return
			}
		case <-ctx.Done():
			t.Fatalf("live turn: %v", ctx.Err())
		}
	}
}
