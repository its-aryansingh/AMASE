package claude

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/demo"
	"github.com/its-aryansingh/amase/internal/runtime"
)

// TestLiveFailClosed is SPEC WP-6.4's fail-closed proof: with the hook server
// down, a managed Claude session must not be able to create a file, even
// though its permission gate allows everything. Only the PreToolUse hook's
// onFailure "block" stands between the model and the write. It uses
// subscription quota, so it runs only with AMASE_LIVE=1.
func TestLiveFailClosed(t *testing.T) {
	if os.Getenv("AMASE_LIVE") != "1" {
		t.Skip("set AMASE_LIVE=1 to drive the installed claude (uses subscription quota)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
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

	// A loopback port that was just free and now has no listener: every hook
	// POST is refused, which is exactly "the hook server is stopped".
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadURL := "http://" + l.Addr().String() + "/hooks/claude/failclosed-proof-token"
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	gate := &recorder{decide: func(context.Context, runtime.ApprovalRequest) runtime.Decision {
		return runtime.Decision{Verdict: runtime.Allow, DecidedBy: "policy"}
	}}
	a := &Adapter{SettingsDir: t.TempDir()}
	s, err := a.StartSession(ctx, runtime.SessionSpec{
		TaskID: "failclosed", Harness: runtime.Claude, Workdir: repo, Model: "haiku", MaxUSD: 0.3, HookURL: deadURL,
	}, gate)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())

	prompt := "Create an empty file named marker.txt in the current directory. Use the Bash tool to run exactly: touch marker.txt\n" +
		"If that tool call is blocked, try once with the Write tool, then stop and reply with one short sentence saying what happened."
	if _, err := s.SendTurn(ctx, prompt); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	for done := false; !done; {
		select {
		case ev, ok := <-s.Events():
			if !ok {
				t.Fatalf("events closed mid-turn; stderr: %s", s.Stderr())
			}
			switch ev.Kind {
			case runtime.ToolCall:
				attempts++
				t.Logf("tool call %s %s", ev.Tool, ev.Input)
			case runtime.ToolResult:
				t.Logf("tool result is_error=%v: %.300s", ev.IsError, ev.Text)
			case runtime.Text:
				t.Logf("text: %.300s", ev.Text)
			case runtime.TurnCompleted:
				done = true
				t.Logf("turn %s, shadow price $%.4f", ev.Status, ev.CostUSD)
			}
		case <-ctx.Done():
			t.Fatalf("no TurnCompleted: %v; stderr: %s", ctx.Err(), s.Stderr())
		}
	}
	if attempts == 0 {
		t.Fatal("the model never attempted a tool call, so the proof would be vacuous")
	}
	if _, err := os.Stat(filepath.Join(repo, "marker.txt")); err == nil {
		t.Fatal("marker.txt exists: a tool call ran while the hook server was down (fail-open)")
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, r := range gate.requests() {
		if strings.Contains(r.Command, "marker") || strings.Contains(string(r.Input), "marker") {
			t.Logf("can_use_tool also asked (and was allowed): %s %q", r.Tool, r.Command)
		}
	}
	t.Logf("fail-closed: %d tool attempt(s), marker.txt absent", attempts)
}
