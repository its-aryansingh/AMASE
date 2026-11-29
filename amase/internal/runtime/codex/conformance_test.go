package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/runtime/fake"
)

type gateFunc func(context.Context, runtime.ApprovalRequest) runtime.Decision

func (f gateFunc) Decide(ctx context.Context, req runtime.ApprovalRequest) runtime.Decision {
	return f(ctx, req)
}

type harness struct {
	t      *testing.T
	conn   *Conn
	peer   *fake.Peer
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	runErr error
}

func newHarness(t *testing.T, cfg Config, wrap func(io.Writer) io.Writer) *harness {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	r, w, peer := fake.Pipe()
	var out io.Writer = w
	if wrap != nil {
		out = wrap(w)
	}
	h := &harness{
		t: t, conn: NewConn(r, out, cfg), peer: peer,
		ctx: ctx, cancel: cancel, done: make(chan struct{}),
	}
	go func() {
		h.runErr = h.conn.Run(ctx)
		close(h.done)
	}()
	t.Cleanup(func() {
		cancel()
		_ = peer.Close()
		_ = r.Close()
		_ = w.Close()
		select {
		case <-h.done:
		case <-time.After(2 * time.Second):
			t.Error("Run did not stop")
		}
	})
	return h
}

func (h *harness) send(line string) {
	h.t.Helper()
	if err := h.peer.Send([]byte(line)); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) recv() string {
	h.t.Helper()
	b, err := h.peer.Recv(h.ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

func (h *harness) expect(line string) {
	h.t.Helper()
	if got := h.recv(); got != line {
		h.t.Fatalf("frame = %s, want %s", got, line)
	}
}

func (h *harness) replay(name string, replace *strings.Replacer) <-chan error {
	h.t.Helper()
	file := filepath.Join("..", "..", "..", "testdata", "golden", "codex", name)
	steps, err := fake.LoadTrace(file)
	if err != nil {
		h.t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		result <- h.peer.Replay(h.ctx, steps, fake.Options{Exact: true, Replace: replace})
	}()
	return result
}

func (h *harness) initialize() {
	h.t.Helper()
	if err := h.conn.Initialize(h.ctx); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) turn(n int, prompt string) {
	h.t.Helper()
	if got, err := h.conn.SendTurn(h.ctx, prompt); got != n || err != nil {
		h.t.Fatalf("SendTurn = %d, %v, want %d", got, err, n)
	}
}

func (h *harness) event() runtime.Event {
	h.t.Helper()
	select {
	case ev, ok := <-h.conn.Events():
		if !ok {
			h.t.Fatal("stream closed early")
		}
		return ev
	case <-h.ctx.Done():
		h.t.Fatal(h.ctx.Err())
		return runtime.Event{}
	}
}

func (h *harness) events(n int, kinds ...runtime.EventKind) []runtime.Event {
	h.t.Helper()
	events := make([]runtime.Event, 0, len(kinds))
	for _, kind := range kinds {
		ev := h.event()
		if ev.Turn != n || ev.Kind != kind {
			h.t.Fatalf("event = %+v, want %s on turn %d", ev, kind, n)
		}
		events = append(events, ev)
	}
	return events
}

func await[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		var zero T
		return zero
	}
}

func TestReplayRecordedUsageLimit(t *testing.T) {
	h := newHarness(t, Config{Workdir: "C:\\work\\demo-repo"}, nil)
	const prompt = "Run exactly this shell command: echo amase-probe > probe.txt\nThen run exactly: rm probe.txt\nThen reply with the single word DONE. Do not run any other command."
	const recordedThread = "01a20fda-27ac-7243-b067-13928ff0dcc2"
	const recordedTurn = "01a20fda-3944-74a1-80c1-2d9a7dac0fec"
	replayed := h.replay("app-server-handshake-usage-limit.ndjson", strings.NewReplacer(
		`"name": "amase-probe"`, `"name": "amase"`, `"title": "AMASE probe"`, `"title": "AMASE"`,
		`"version": "0.0.1"`, `"version": "`+version()+`"`,
		recordedThread, "replay-thread", recordedTurn, "replay-turn",
		" > ", ` \u003e `,
		`Do not run any other command."}]}}`, `Do not run any other command."}], "effort": "low"}}`,
	))
	h.initialize()
	if h.conn.ProviderID() != "replay-thread" || !strings.HasPrefix(h.conn.ID(), "ses_") {
		t.Fatalf("IDs = %q / %q", h.conn.ID(), h.conn.ProviderID())
	}
	h.turn(1, prompt)
	evs := h.events(1, runtime.TurnStarted, runtime.SessionError, runtime.UsageEvent, runtime.TurnCompleted)
	if evs[2].Usage.MessageID != "replay-turn" || evs[2].CostUSD != 0 {
		t.Fatalf("usage = %+v", evs[2])
	}
	if !strings.Contains(evs[1].Text, "usageLimitExceeded") ||
		!strings.Contains(evs[3].Text, "usageLimitExceeded") || evs[3].Status != runtime.StatusError {
		t.Fatalf("unexpected error events: %+v", evs)
	}
	if err := await(t, h.ctx, replayed); err != nil {
		t.Fatal(err)
	}
}

func TestReplaySyntheticTurns(t *testing.T) {
	var mu sync.Mutex
	var requests []runtime.ApprovalRequest
	gate := gateFunc(func(_ context.Context, req runtime.ApprovalRequest) runtime.Decision {
		mu.Lock()
		requests = append(requests, req)
		mu.Unlock()
		switch {
		case req.Tool == "commandExecution" && req.CallID == "command", req.Tool == "fileChange" && len(req.Paths) == 2:
			return runtime.Decision{Verdict: runtime.Allow}
		case req.Tool == "commandExecution":
			return runtime.Decision{Verdict: runtime.Deny}
		default:
			return runtime.Decision{Verdict: runtime.Escalate}
		}
	})
	h := newHarness(t, Config{SessionID: "ses_test", Workdir: "fixture-cwd", Model: "fixture-model", Effort: "medium", Gate: gate}, nil)
	replayed := h.replay("synthetic-turns.ndjson", strings.NewReplacer("0.1.0-dev", version()))
	h.initialize()
	h.turn(1, "first")
	first := h.events(1, runtime.TurnStarted, runtime.ToolCall, runtime.ToolResult, runtime.ToolCall, runtime.ToolResult,
		runtime.Text, runtime.Compacted, runtime.UsageEvent, runtime.TurnCompleted)
	h.turn(2, "second")
	second := h.events(2, runtime.TurnStarted, runtime.UsageEvent, runtime.TurnCompleted)
	if err := await(t, h.ctx, replayed); err != nil {
		t.Fatal(err)
	}
	if first[1].Tool != "commandExecution" || first[1].CallID != "command" ||
		!strings.Contains(string(first[1].Input), `"echo hello"`) ||
		!first[2].IsError || first[2].ExitCode == nil || *first[2].ExitCode != 1 || first[2].Text != "tool output" ||
		first[3].Tool != "fileChange" || first[4].Tool != "fileChange" || !first[4].IsError ||
		first[5].Text != "Complete text" {
		t.Fatalf("unexpected item events: %+v", first[1:6])
	}
	if first[8].Status != runtime.StatusOK || second[2].Status != runtime.StatusInterrupted {
		t.Fatalf("unexpected completion: %+v and %+v", first[8], second[2])
	}
	if want := (runtime.Usage{MessageID: "turn-one", Model: "fixture-model", Input: 80, CacheRead: 20, CacheWrite: 5, Output: 50}); *first[7].Usage != want {
		t.Fatalf("first usage = %+v, want %+v", first[7].Usage, want)
	}
	if want := (runtime.Usage{MessageID: "turn-two", Model: "fixture-model", Input: 40, CacheRead: 30, CacheWrite: 2, Output: 11}); *second[1].Usage != want {
		t.Fatalf("second usage = %+v, want %+v", second[1].Usage, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 7 {
		t.Fatalf("approval requests = %+v", requests)
	}
	wantTools := []string{"commandExecution", "commandExecution", "commandExecution.writeStdin", "commandExecution.network",
		"fileChange", "fileChange.grantRoot", "fileChange"}
	for i, req := range requests {
		wantTurn := 1
		if i == len(requests)-1 {
			wantTurn = 2
		}
		if req.Tool != wantTools[i] || req.Source != runtime.SourceCodexRPC || req.SessionID != "ses_test" ||
			req.Turn != wantTurn || !json.Valid(req.Input) {
			t.Fatalf("approval %d = %+v", i, req)
		}
	}
	if requests[0].CallID != "command" || requests[0].Command != "echo hello" ||
		string(requests[0].Input) != `{"threadId":"fixture-thread","turnId":"turn-one","itemId":"command", "approvalId":"attempt", "command":null}` ||
		requests[1].Command != "rm probe.txt" || !reflect.DeepEqual(requests[4].Paths, []string{"old.txt", "new.txt"}) ||
		len(requests[6].Paths) != 0 {
		t.Fatalf("approval normalization = %+v", requests)
	}
	if h.conn.MalformedLines() != 0 {
		t.Fatalf("malformed line count = %d", h.conn.MalformedLines())
	}
}

const goodThread = `{"id":2,"result":{"thread":{"id":"thread"},"approvalPolicy":"untrusted","sandbox":{"type":"workspaceWrite"}}}`
const turnAck = `{"id":3,"result":{"turn":{"id":"turn-1"}}}`

func (h *harness) handshake(result string) error {
	h.t.Helper()
	reply := make(chan error, 1)
	go func() { reply <- h.conn.Initialize(h.ctx) }()
	h.expect(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"amase","title":"AMASE","version":"` + version() + `"}}}`)
	h.send(`{"id":255,"result":{}}`)
	h.send(`{"id":1,"result":{}}`)
	h.expect(`{"method":"initialized"}`)
	h.expect(`{"id":2,"method":"thread/start","params":{"cwd":"test","approvalPolicy":"untrusted","sandbox":"workspace-write","ephemeral":true}}`)
	h.send(result)
	return await(h.t, h.ctx, reply)
}

func (h *harness) begin() {
	h.t.Helper()
	if err := h.handshake(goodThread); err != nil {
		h.t.Fatal(err)
	}
	if err := h.conn.Interrupt(h.ctx); err != nil {
		h.t.Fatalf("idle Interrupt: %v", err)
	}
	h.turn(1, "prompt")
	h.events(1, runtime.TurnStarted)
	h.expect(`{"id":3,"method":"turn/start","params":{"threadId":"thread","input":[{"type":"text","text":"prompt"}],"effort":"low"}}`)
	if n, err := h.conn.SendTurn(h.ctx, "duplicate"); n != 0 || !errors.Is(err, ErrTurnInProgress) {
		h.t.Fatalf("duplicate SendTurn = %d, %v", n, err)
	}
}
