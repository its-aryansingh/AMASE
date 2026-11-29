package broker_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
)

type evaluator func(runtime.ApprovalRequest, policy.Workspace) (runtime.Decision, policy.Action)

func (f evaluator) Evaluate(req runtime.ApprovalRequest, ws policy.Workspace) (runtime.Decision, policy.Action) {
	return f(req, ws)
}

func verdict(v runtime.Verdict) evaluator {
	return func(runtime.ApprovalRequest, policy.Workspace) (runtime.Decision, policy.Action) {
		return runtime.Decision{Verdict: v, DecidedBy: "policy", Fingerprint: "fingerprint", Rules: []string{"rule"}}, policy.Action{}
	}
}

type journal struct {
	mu       sync.Mutex
	events   []event.Envelope
	receipts []policy.Receipt
}

func (j *journal) Emit(e event.Envelope) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.events = append(j.events, e)
	return true
}

func (j *journal) Receipt(v any) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.receipts = append(j.receipts, v.(policy.Receipt))
	return true
}

var binding = broker.Binding{Repo: "repo", Task: "task"}
var request = runtime.ApprovalRequest{
	SessionID: "session", CallID: "call", Turn: 3, Tool: "execute", Command: "git status", Source: runtime.SourceACP,
}

func newBroker(t testing.TB, o broker.Options) *broker.Broker {
	t.Helper()
	b, err := broker.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b
}

func recv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for broker")
		var zero T
		return zero
	}
}

func TestEscalationOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		want     runtime.Verdict
		by       string
		reason   string
		terminal event.Type
		receipts int
	}{
		{"resolve", runtime.Allow, "human", "reviewed", event.ApprovalResolved, 1},
		{"timeout", runtime.Deny, "timeout", "approval timed out", event.ApprovalResolved, 1},
		{"cancel", runtime.Deny, "policy", "withdrawn", event.ApprovalExpired, 0},
		{"close", runtime.Deny, "timeout", "broker closed", event.ApprovalResolved, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
			timeout := time.Minute
			if tc.name == "timeout" {
				timeout = 15 * time.Millisecond
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			j := new(journal)
			notify := make(chan broker.Pending, 2)
			b := newBroker(t, broker.Options{
				Engine: verdict(runtime.Escalate), Recorder: j, Timeout: timeout,
				Notify: func(p broker.Pending) { notify <- p }, Now: func() time.Time { return now },
			})
			decision := make(chan runtime.Decision, 1)
			go func() { decision <- b.Gate(binding).Decide(ctx, request) }()
			p := recv(t, notify)
			if p.Repo != binding.Repo || p.Task != binding.Task || p.Session != request.SessionID ||
				p.CallID != request.CallID || p.Turn != request.Turn || p.Command != request.Command ||
				!p.Deadline.Equal(now.Add(timeout)) || !strings.HasPrefix(p.ID, "apr_") {
				t.Fatalf("bad pending approval: %+v", p)
			}
			switch tc.name {
			case "resolve":
				p.Rules[0] = "notification copy"
				current := b.Pending()
				if len(current) != 1 || current[0].Rules[0] != "rule" {
					t.Fatalf("unexpected pending state: %+v", current)
				}
				current[0].Rules[0] = "pending copy"
				if got := b.Pending()[0].Rules[0]; got != "rule" {
					t.Fatalf("Pending leaked mutable rules: %q", got)
				}
				if err := b.Resolve(p.ID, true, "reviewed", "human"); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				cancel()
				if err := b.Resolve(p.ID, true, "too late", "human"); !errors.Is(err, broker.ErrUnknownApproval) {
					t.Fatalf("Resolve after cancellation = %v", err)
				}
			case "close":
				b.Close()
				b.Close()
			}
			got := recv(t, decision)
			if got.Verdict != tc.want || got.DecidedBy != tc.by || got.Reason != tc.reason {
				t.Fatalf("Decide = %+v", got)
			}
			if len(notify) != 0 || len(b.Pending()) != 0 || !errors.Is(b.Resolve(p.ID, true, "", "human"), broker.ErrUnknownApproval) {
				t.Fatal("approval was notified twice or remained pending after settlement")
			}
			assertEvents(t, j.events, event.PolicyDecided, event.ApprovalRequested, tc.terminal)
			var initial event.PolicyDecidedData
			if err := j.events[0].Decode(&initial); err != nil || initial.Verdict != "escalate" || initial.Source != request.Source ||
				initial.Fingerprint != "fingerprint" || !slices.Equal(initial.Rules, []string{"rule"}) {
				t.Fatalf("bad policy event: %+v (%v)", initial, err)
			}
			if tc.terminal == event.ApprovalResolved {
				var final event.ApprovalResolvedData
				if err := j.events[2].Decode(&final); err != nil || final.ApprovalID != p.ID || final.By != tc.by ||
					final.Decision != string(tc.want) || final.Reason != tc.reason {
					t.Fatalf("bad resolution event: %+v (%v)", final, err)
				}
			} else {
				var final event.ApprovalExpiredData
				if err := j.events[2].Decode(&final); err != nil || final.ApprovalID != p.ID || final.Reason != "withdrawn" {
					t.Fatalf("bad expiry event: %+v (%v)", final, err)
				}
			}
			if len(j.receipts) != tc.receipts {
				t.Fatalf("receipts = %+v", j.receipts)
			}
			if tc.receipts == 1 {
				r := j.receipts[0]
				if r.CallID != request.CallID || r.Verdict != string(tc.want) || r.DecidedBy != tc.by || r.Reason != tc.reason {
					t.Fatalf("bad receipt: %+v", r)
				}
			}
		})
	}
}

func assertEvents(t *testing.T, events []event.Envelope, want ...event.Type) {
	t.Helper()
	var got []event.Type
	for _, e := range events {
		if e.Repo != binding.Repo || e.Task != binding.Task || e.Session != request.SessionID || e.Turn != request.Turn {
			t.Fatalf("event is missing correlation IDs: %+v", e)
		}
		got = append(got, e.Type)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestCwdGuardAndUnknownVerdict(t *testing.T) {
	root := filepath.Join(t.TempDir(), "worktree")
	for _, tc := range []struct {
		name, cwd string
		policy    runtime.Verdict
		want      runtime.Verdict
	}{
		{"root", root, runtime.Allow, runtime.Allow},
		{"child", filepath.Join(root, "..child"), runtime.Allow, runtime.Allow},
		{"sibling", root + "-other", runtime.Allow, runtime.Escalate},
		{"relative", "child", runtime.Allow, runtime.Escalate},
		{"deny", filepath.Dir(root), runtime.Deny, runtime.Deny},
		{"unknown", root, "unknown", runtime.Deny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertCwdGuardCase(t, root, tc.cwd, tc.policy, tc.want)
		})
	}
}

func TestCwdGuardLinks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, root, outside string) string
		want  runtime.Verdict
	}{
		{
			name: "plain subdir",
			setup: func(t *testing.T, root, _ string) string {
				sub := filepath.Join(root, "sub", "dir")
				if err := os.MkdirAll(sub, 0o755); err != nil {
					t.Fatal(err)
				}
				return sub
			},
			want: runtime.Allow,
		},
		{
			name: "missing subdir",
			setup: func(t *testing.T, root, _ string) string {
				if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
					t.Fatal(err)
				}
				return filepath.Join(root, "sub", "missing")
			},
			want: runtime.Allow,
		},
		{
			name: "symlink outside",
			setup: func(t *testing.T, root, outside string) string {
				return createLinkOutside(t, root, outside, false)
			},
			want: runtime.Escalate,
		},
		{
			name: "nested through symlink",
			setup: func(t *testing.T, root, outside string) string {
				return nestedThroughLink(t, createLinkOutside(t, root, outside, false), outside)
			},
			want: runtime.Escalate,
		},
		{
			name: "windows junction outside",
			setup: func(t *testing.T, root, outside string) string {
				return createLinkOutside(t, root, outside, true)
			},
			want: runtime.Escalate,
		},
		{
			name: "nested through windows junction",
			setup: func(t *testing.T, root, outside string) string {
				return nestedThroughLink(t, createLinkOutside(t, root, outside, true), outside)
			},
			want: runtime.Escalate,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "worktree")
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			outside := t.TempDir()
			assertCwdGuardCase(t, root, tc.setup(t, root, outside), runtime.Allow, tc.want)
		})
	}
}

func createLinkOutside(t *testing.T, root, outside string, junction bool) string {
	t.Helper()
	if !junction {
		link := filepath.Join(root, "link")
		if err := os.Symlink(outside, link); err != nil {
			t.Skipf("cannot create symlinks here: %v", err)
		}
		return link
	}
	if goruntime.GOOS != "windows" {
		t.Skip("junctions are Windows-only")
	}
	link := filepath.Join(root, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("cannot create junction here: %v (%s)", err, bytes.TrimSpace(out))
	}
	return link
}

func nestedThroughLink(t *testing.T, link, outside string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(outside, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(link, "nested")
}

func assertCwdGuardCase(t *testing.T, root, cwd string, policy, want runtime.Verdict) {
	t.Helper()
	bd := binding
	bd.Workspace.Root = root
	req := request
	req.Input, _ = json.Marshal(map[string]string{"cwd": cwd})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j := new(journal)
	b := newBroker(t, broker.Options{Engine: verdict(policy), Recorder: j, Notify: func(broker.Pending) { cancel() }})
	d := b.Gate(bd).Decide(ctx, req)
	var logged event.PolicyDecidedData
	if len(j.events) == 0 {
		t.Fatal("missing policy event")
	}
	if err := j.events[0].Decode(&logged); err != nil || logged.Verdict != string(want) {
		t.Fatalf("policy event = %+v (%v), want %s", logged, err, want)
	}
	if want == runtime.Escalate {
		if d.Verdict != runtime.Deny || logged.Reason != "the command runs outside the task worktree" {
			t.Fatalf("bad guarded outcome: %+v, %+v", d, logged)
		}
		assertEvents(t, j.events, event.PolicyDecided, event.ApprovalRequested, event.ApprovalExpired)
		return
	}
	assertEvents(t, j.events, event.PolicyDecided)
	if d.Verdict != want || len(j.receipts) != 1 {
		t.Fatalf("Decide = %+v with %d receipts", d, len(j.receipts))
	}
}

func TestCloseDrainsAllPendingInDeadlineOrder(t *testing.T) {
	j := new(journal)
	notify := make(chan broker.Pending, 2)
	now := time.Now()
	b := newBroker(t, broker.Options{
		Engine: verdict(runtime.Escalate), Recorder: j,
		Notify: func(p broker.Pending) { notify <- p },
		Now: func() time.Time {
			now = now.Add(-time.Second)
			return now
		},
	})
	done := make(chan runtime.Decision, 2)
	var ids []string
	for _, call := range []string{"first", "second"} {
		req := request
		req.CallID = call
		go func() { done <- b.Gate(binding).Decide(context.Background(), req) }()
		ids = append(ids, recv(t, notify).ID)
	}
	pending := b.Pending()
	if len(pending) != 2 || pending[0].ID != ids[1] || pending[1].ID != ids[0] {
		t.Fatalf("pending order = %+v", pending)
	}
	b.Close()
	for range ids {
		d := recv(t, done)
		if d.Verdict != runtime.Deny || d.DecidedBy != "timeout" || d.Reason != "broker closed" {
			t.Fatalf("shutdown decision = %+v", d)
		}
	}
	if len(b.Pending()) != 0 || len(j.receipts) != 2 {
		t.Fatalf("pending = %v, receipts = %+v", b.Pending(), j.receipts)
	}
}

func TestHookAndBrokerShareReceipts(t *testing.T) {
	j := new(journal)
	receipts := hooks.NewReceiptSet()
	engine := verdict(runtime.Allow)
	h, err := hooks.New(hooks.Options{Engine: engine, Recorder: j, Receipts: receipts})
	if err != nil {
		t.Fatal(err)
	}
	b := newBroker(t, broker.Options{Engine: engine, Recorder: j, Receipts: receipts})
	token := hooks.NewToken()
	if err := h.Register(token, hooks.Binding{
		Repo: binding.Repo, Task: binding.Task, Session: request.SessionID, Turn: func() int { return request.Turn },
	}); err != nil {
		t.Fatal(err)
	}
	body := `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"call"}`
	w := httptest.NewRecorder()
	h.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/hooks/claude/"+token, strings.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("PreToolUse = %d: %s", w.Code, w.Body.String())
	}
	req := request
	req.Source = runtime.SourceCanUseTool
	if d := b.Gate(binding).Decide(context.Background(), req); d.Verdict != runtime.Allow {
		t.Fatalf("broker decision = %+v", d)
	}
	assertEvents(t, j.events, event.ToolRequested, event.PolicyDecided, event.PolicyDecided)
	if len(j.receipts) != 1 || j.receipts[0].Source != runtime.SourcePreToolUse {
		t.Fatalf("receipts = %+v", j.receipts)
	}
	h.Unregister(token)
	b.Gate(binding).Decide(context.Background(), req)
	if len(j.receipts) != 2 {
		t.Fatal("unregister did not release shared receipt state")
	}
}

type discardRecorder struct{}

func (discardRecorder) Emit(event.Envelope) bool { return true }
func (discardRecorder) Receipt(any) bool         { return true }

func BenchmarkDecide(b *testing.B) {
	g := newBroker(b, broker.Options{Engine: policy.NewEngine(), Recorder: discardRecorder{}}).Gate(binding)
	req := request
	req.CallID = ""
	req.Input = json.RawMessage(`{"command":"git status"}`)
	b.ReportAllocs()
	for b.Loop() {
		if d := g.Decide(context.Background(), req); d.Verdict != runtime.Allow {
			b.Fatalf("Decide = %+v", d)
		}
	}
}
