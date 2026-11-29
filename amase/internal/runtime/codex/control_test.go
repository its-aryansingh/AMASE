package codex

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/runtime"
)

func TestHandshakeRejectsUngovernedThread(t *testing.T) {
	cases := map[string]string{
		"policy":     strings.Replace(goodThread, `"untrusted"`, `"never"`, 1),
		"sandbox":    strings.Replace(goodThread, `"workspaceWrite"`, `"dangerFullAccess"`, 1),
		"missing id": strings.Replace(goodThread, `"id":"thread"`, "", 1),
		"rpc error":  `{"id":2,"error":{"code":-32602,"message":"sandbox unavailable"}}`,
	}
	for name, result := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Config{Workdir: "test"}, nil)
			if err := h.handshake(result); err == nil || !strings.Contains(err.Error(), "thread/start") {
				t.Fatalf("handshake = %v", err)
			}
			if h.conn.ProviderID() != "" {
				t.Fatal("ungoverned thread was published")
			}
			if n, err := h.conn.SendTurn(h.ctx, "must not send"); n != 0 || err == nil {
				t.Fatalf("SendTurn = %d, %v", n, err)
			}
		})
	}
}

func TestFailClosedApprovals(t *testing.T) {
	cases := map[string]struct {
		gate   runtime.Gate
		params string
	}{
		"nil gate":         {nil, `{"threadId":"thread","turnId":"turn-1","itemId":"x","command":"echo hello"}`},
		"unknown verdict":  {fixedVerdict("unknown"), `{"threadId":"thread","turnId":"turn-1","itemId":"x","command":"echo hello"}`},
		"invalid command":  {fixedVerdict(runtime.Allow), `{"threadId":"thread","turnId":"turn-1","itemId":"x","command":["echo","hello"]}`},
		"absent item ID":   {fixedVerdict(runtime.Allow), `{"threadId":"thread","turnId":"turn-1","command":"echo hello"}`},
		"absent thread":    {fixedVerdict(runtime.Allow), `{"turnId":"turn-1","itemId":"x","command":"echo hello"}`},
		"absent turn":      {fixedVerdict(runtime.Allow), `{"threadId":"thread","itemId":"x","command":"echo hello"}`},
		"unrelated thread": {fixedVerdict(runtime.Allow), `{"threadId":"different","turnId":"turn-1","itemId":"x","command":"echo hello"}`},
		"unrelated turn":   {fixedVerdict(runtime.Allow), `{"threadId":"thread","turnId":"different","itemId":"x","command":"echo hello"}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Config{Workdir: "test", Gate: tc.gate}, nil)
			h.begin()
			h.send(turnAck)
			h.send(`{"id":23,"method":"item/commandExecution/requestApproval","params":` + tc.params + "}")
			h.expect(`{"id":23,"result":{"decision":"decline"}}`)
		})
	}
}

func fixedVerdict(v runtime.Verdict) runtime.Gate {
	return gateFunc(func(context.Context, runtime.ApprovalRequest) runtime.Decision {
		return runtime.Decision{Verdict: v}
	})
}

func TestInterruptBeforeTurnAcknowledgment(t *testing.T) {
	h := newHarness(t, Config{Workdir: "test"}, nil)
	h.begin()
	got := make(chan operationResult, 1)
	select {
	case h.conn.commands <- operation{kind: opInterrupt, ctx: h.ctx, reply: got}:
	case <-h.ctx.Done():
		t.Fatal(h.ctx.Err())
	}
	h.send(turnAck)
	h.expect(`{"id":4,"method":"turn/interrupt","params":{"threadId":"thread","turnId":"turn-1"}}`)
	h.send(`{"id":4,"result":{}}`)
	if err := await(t, h.ctx, got).err; err != nil {
		t.Fatal(err)
	}
	h.send(`{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"turn-1","status":"interrupted"}}}`)
	if ev := h.events(1, runtime.UsageEvent, runtime.TurnCompleted)[1]; ev.Status != runtime.StatusInterrupted || ev.IsError {
		t.Fatalf("completion = %+v", ev)
	}
}

func TestEOFCancelsPendingApprovalAndWaitsForGate(t *testing.T) {
	started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	gate := gateFunc(func(ctx context.Context, req runtime.ApprovalRequest) runtime.Decision {
		if req.CallID != "pending" {
			return runtime.Decision{Verdict: runtime.Allow}
		}
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release
		return runtime.Decision{Verdict: runtime.Allow}
	})
	h := newHarness(t, Config{Workdir: "test", Gate: gate}, nil)
	defer closeRelease(release)
	h.begin()
	h.send(turnAck)
	h.send(`{"id":"standing","method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"pending","command":"echo pending"}}`)
	await(t, h.ctx, started)
	h.send(`{"id":"immediate","method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"other","command":"echo ready"}}`)
	h.expect(`{"id":"immediate","result":{"decision":"accept"}}`)
	if err := h.peer.CloseSend(); err != nil {
		t.Fatal(err)
	}
	await(t, h.ctx, canceled)
	evs := h.events(1, runtime.SessionError, runtime.TurnCompleted)
	if evs[1].Status != runtime.StatusError || !strings.Contains(evs[1].Text, "ended mid-turn") {
		t.Fatalf("completion = %+v", evs[1])
	}
	select {
	case <-h.done:
		t.Fatal("Run returned before the gate did")
	default:
	}
	close(release)
	h.expect(`{"id":"standing","result":{"decision":"decline"}}`)
	await(t, h.ctx, h.done)
	if _, open := <-h.conn.Events(); open || h.runErr != nil {
		t.Fatalf("stream open = %v, Run = %v", open, h.runErr)
	}
	if _, err := h.conn.SendTurn(h.ctx, "after EOF"); !errors.Is(err, ErrClosed) {
		t.Fatalf("SendTurn after EOF = %v", err)
	}
}

func closeRelease(ch chan struct{}) {
	select {
	case <-ch:
	default:
		close(ch)
	}
}

func TestRunCancellationDeclinesLateAllow(t *testing.T) {
	started := make(chan struct{})
	gate := gateFunc(func(ctx context.Context, _ runtime.ApprovalRequest) runtime.Decision {
		close(started)
		<-ctx.Done()
		return runtime.Decision{Verdict: runtime.Allow}
	})
	h := newHarness(t, Config{Workdir: "test", Gate: gate}, nil)
	h.begin()
	h.send(turnAck)
	h.send(`{"id":24,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"x","command":"echo hello"}}`)
	await(t, h.ctx, started)
	h.cancel()
	idleCtx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	b, err := h.peer.Recv(idleCtx)
	if err != nil || string(b) != `{"id":24,"result":{"decision":"decline"}}` {
		t.Fatalf("response = %s, %v", b, err)
	}
	await(t, idleCtx, h.done)
	if !errors.Is(h.runErr, context.Canceled) {
		t.Fatalf("Run = %v", h.runErr)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestApprovalWriteFailureEndsTransport(t *testing.T) {
	wrap := func(w io.Writer) io.Writer {
		return writerFunc(func(p []byte) (int, error) {
			if strings.Contains(string(p), `"decision":"accept"`) {
				return w.Write(p[:len(p)-2])
			}
			return w.Write(p)
		})
	}
	h := newHarness(t, Config{Workdir: "test", Gate: fixedVerdict(runtime.Allow)}, wrap)
	h.begin()
	h.send(turnAck)
	h.send(`{"id":24,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"x","command":"echo hello"}}`)
	evs := h.events(1, runtime.SessionError, runtime.TurnCompleted)
	if evs[1].Status != runtime.StatusError || !strings.Contains(evs[0].Text, "short write") {
		t.Fatalf("events = %+v", evs)
	}
	await(t, h.ctx, h.done)
	if !errors.Is(h.runErr, io.ErrShortWrite) {
		t.Fatalf("Run = %v", h.runErr)
	}
}

func TestMalformedAndTwoMiBFrames(t *testing.T) {
	h := newHarness(t, Config{Workdir: "test"}, nil)
	h.begin()
	h.send(turnAck)
	for _, malformed := range []string{"broken JSON", `{"id":false,"method":"x"}`, `null`, `{}`} {
		h.send(malformed)
	}
	message := strings.Repeat("X", 2<<20)
	h.send(`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"large","text":"` + message + `"}}}`)
	if ev := h.events(1, runtime.Text)[0]; ev.Text != message {
		t.Fatalf("got %d bytes, want %d", len(ev.Text), len(message))
	}
	if got := h.conn.MalformedLines(); got != 4 {
		t.Fatalf("malformed line count = %d, want 4", got)
	}
}

func TestTurnStartRPCErrorIsTerminalForTheTurn(t *testing.T) {
	h := newHarness(t, Config{Workdir: "test"}, nil)
	h.begin()
	h.send(`{"id":3,"error":{"code":-32602,"message":"invalid effort"}}`)
	evs := h.events(1, runtime.SessionError, runtime.TurnCompleted)
	if evs[1].Status != runtime.StatusError || !strings.Contains(evs[1].Text, "invalid effort") {
		t.Fatalf("completion = %+v", evs[1])
	}
	h.turn(2, "another")
	h.events(2, runtime.TurnStarted)
}
