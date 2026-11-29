package codex

import (
	"context"
	"testing"

	"github.com/its-aryansingh/amase/internal/runtime"
)

func TestApprovalCommand(t *testing.T) {
	for _, tc := range []struct {
		wire, command string
		parsed        bool
	}{
		{`/bin/bash -lc 'git status --short'`, `git status --short`, true},
		{`sh -c 'git status --short'`, `git status --short`, true},
		{`'/some path/zsh' -lc "git status --short"`, `git status --short`, true},
		{`bash -lc 'git status --short -- '\''a b'\'''`, `git status --short -- 'a b'`, true},
		{`git status -- 'a b'`, `git status -- 'a b'`, true},
		{`git status -- a\ b`, `git status -- 'a b'`, true},
		{`git status -- ''`, `git status -- ''`, true},
		{`bash -lc 'git status | cat'`, `git status | cat`, true},
		{`'C:\Program Files\PowerShell\7\pwsh.exe' -Command 'git status'`, ``, false},
		{`cmd /c 'git status'`, ``, false},
		{`fish -c 'git status'`, ``, false},
		{`bash -lc 'git status' arg`, ``, false},
		{`bash -lc 'git status`, ``, false},
		{`git status | cat`, ``, false},
		{`bash -lc "git status $flags"`, ``, false},
	} {
		got, parsed := approvalCommand(tc.wire)
		if parsed != tc.parsed || (parsed && got != tc.command) || (!parsed && got != tc.wire) {
			t.Errorf("approvalCommand(%q) = %q, %t", tc.wire, got, parsed)
		}
	}
}

func TestEarlyApprovalBindsAfterExactTurnAcknowledgment(t *testing.T) {
	seen := make(chan runtime.ApprovalRequest, 2)
	gate := gateFunc(func(_ context.Context, req runtime.ApprovalRequest) runtime.Decision {
		seen <- req
		return runtime.Decision{Verdict: runtime.Allow}
	})
	h := newHarness(t, Config{Workdir: "test", Gate: gate}, nil)
	h.begin()
	h.send(`{"id":21,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"foreign","itemId":"wrong","command":"git status"}}`)
	h.send(`{"id":22,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"right","command":"git status"}}`)
	h.send(`{"id":23,"method":"probe"}`)
	h.expect(`{"id":23,"error":{"code":-32601,"message":"amase: probe is not supported"}}`)
	select {
	case req := <-seen:
		t.Fatalf("gate called before turn acknowledgment: %+v", req)
	default:
	}
	h.send(turnAck)
	h.expect(`{"id":21,"result":{"decision":"decline"}}`)
	h.expect(`{"id":22,"result":{"decision":"accept"}}`)
	if req := await(t, h.ctx, seen); req.CallID != "right" {
		t.Fatalf("unexpected gate request: %+v", req)
	}
	h.send(`{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"turn-1","status":"completed"}}}`)
	h.events(1, runtime.UsageEvent, runtime.TurnCompleted)
	h.turn(2, "next")
	h.expect(`{"id":4,"method":"turn/start","params":{"threadId":"thread","input":[{"type":"text","text":"next"}],"effort":"low"}}`)
	h.send(`{"id":24,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"old","command":"git status"}}`)
	h.expect(`{"id":24,"result":{"decision":"decline"}}`)
}

func TestApprovalAttemptDeduplicationUsesItemCallID(t *testing.T) {
	seen := make(chan runtime.ApprovalRequest, 3)
	gate := gateFunc(func(_ context.Context, req runtime.ApprovalRequest) runtime.Decision {
		seen <- req
		return runtime.Decision{Verdict: runtime.Allow}
	})
	h := newHarness(t, Config{Workdir: "test", Gate: gate}, nil)
	h.begin()
	h.send(turnAck)
	const params = `"method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"shared","command":"git status","approvalId":`
	h.send(`{"id":21,` + params + `"a"}}`)
	h.expect(`{"id":21,"result":{"decision":"accept"}}`)
	h.send(`{"id":22,` + params + `"a"}}`)
	h.expect(`{"id":22,"result":{"decision":"decline"}}`)
	h.send(`{"id":23,` + params + `"b"}}`)
	h.expect(`{"id":23,"result":{"decision":"accept"}}`)
	for i := 0; i < 2; i++ {
		if req := await(t, h.ctx, seen); req.CallID != "shared" {
			t.Fatalf("approval %d used call ID %q", i, req.CallID)
		}
	}
	if len(seen) != 0 {
		t.Fatal("duplicate attempt reached the gate")
	}
}

func TestServerResolvedCancelsOnlyMatchingApproval(t *testing.T) {
	started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	gate := gateFunc(func(ctx context.Context, req runtime.ApprovalRequest) runtime.Decision {
		if req.CallID == "withdrawn" {
			close(started)
			<-ctx.Done()
			close(canceled)
			<-release
		}
		return runtime.Decision{Verdict: runtime.Allow}
	})
	h := newHarness(t, Config{Workdir: "test", Gate: gate}, nil)
	defer closeRelease(release)
	h.begin()
	h.send(`{"id":19,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"early","command":"git status"}}`)
	h.send(`{"method":"serverRequest/resolved","params":{"threadId":"thread","requestId":19}}`)
	h.send(turnAck)
	h.send(`{"id":"\u0067one","method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"withdrawn","command":"git status"}}`)
	await(t, h.ctx, started)
	h.send(`{"method":"serverRequest/resolved","params":{"threadId":"foreign","requestId":"gone"}}`)
	h.send(`{"id":20,"method":"probe"}`)
	h.expect(`{"id":20,"error":{"code":-32601,"message":"amase: probe is not supported"}}`)
	select {
	case <-canceled:
		t.Fatal("foreign thread canceled an approval")
	default:
	}
	h.send(`{"method":"serverRequest/resolved","params":{"threadId":"thread","requestId":"gone"}}`)
	await(t, h.ctx, canceled)
	close(release)
	h.conn.decisions.Wait()
	h.send(`{"id":21,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"remaining","command":"git status"}}`)
	h.expect(`{"id":21,"result":{"decision":"accept"}}`)
}
