package codex

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/demo"
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
	"github.com/its-aryansingh/amase/internal/workspace"
)

type journalReplayAdapter struct {
	t      *testing.T
	replay <-chan error
}

func (*journalReplayAdapter) Harness() runtime.Harness { return runtime.Codex }

func (a *journalReplayAdapter) Start(ctx context.Context, spec runtime.SessionSpec, gate runtime.Gate) (runtime.Session, error) {
	h := newHarness(a.t, Config{Workdir: spec.Workdir, Gate: gate}, nil)
	cwd, err := json.Marshal(spec.Workdir)
	if err != nil {
		return nil, err
	}
	// The approval is modeled on the documented 0.166.0 argv rendering.
	a.replay = h.replay("app-server-command-approval-replay.ndjson", strings.NewReplacer(`"fixture-cwd"`, string(cwd), "fixture-version", version()))
	if err := h.conn.Initialize(ctx); err != nil {
		return nil, err
	}
	return journalReplaySession{h.conn, h}, nil
}

type journalReplaySession struct {
	*Conn
	h *harness
}

func (s journalReplaySession) Close(ctx context.Context) error {
	_ = s.h.peer.Close()
	select {
	case <-s.h.done:
		return s.h.runErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestBrokerApprovalReplayJoinsJournalToolCalls(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	layout := paths.Layout{Root: filepath.Join(dir, "state")}
	journal, _, err := store.Open(store.Options{Layout: layout, NoFsync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close(context.Background()) })
	b, err := broker.New(broker.Options{Engine: policy.NewEngine(), Recorder: journal, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	a := &journalReplayAdapter{t: t}
	m, err := workspace.New(workspace.Options{
		Store: journal, Broker: b, Git: gitws.NewManager(layout.Worktrees(), layout.NoHooks()),
		Adapters: map[runtime.Harness]runtime.Adapter{runtime.Codex: a}, Policy: policy.Workspace{Policy: "strict"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if err := m.Close(closeCtx); err != nil {
			t.Error(err)
		}
	}()
	repo := filepath.Join(dir, "demo")
	if _, err := demo.Create(ctx, repo, layout.NoHooks()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RegisterRepo(ctx, repo); err != nil {
		t.Fatal(err)
	}
	records, unsubscribe := journal.Subscribe(0)
	defer unsubscribe()
	task, err := m.CreateTask(ctx, workspace.TaskSpec{Repo: repo, Harness: runtime.Codex, Prompt: "Inspect the demo repository"})
	if err != nil {
		t.Fatal(err)
	}
	if err := await(t, ctx, a.replay); err != nil {
		t.Fatal(err)
	}
	result, err := m.WaitTurn(ctx, task.ID, 1)
	if err != nil || result.Status != runtime.StatusOK {
		t.Fatalf("turn = %+v, %v", result, err)
	}
	assertApprovalJournal(t, ctx, records, task.ID)
}

func assertApprovalJournal(t *testing.T, ctx context.Context, records <-chan store.Committed, taskID string) {
	t.Helper()
	seen := make(map[string]map[event.Type]string)
	for {
		record := await(t, ctx, records).Env
		if record.Task != taskID {
			continue
		}
		if record.Type == event.TurnCompleted {
			break
		}
		switch record.Type {
		case event.ToolRequested, event.PolicyDecided, event.ApprovalRequested, event.ApprovalResolved, event.ToolCompleted:
			var d struct {
				CallID  string `json:"call_id"`
				Verdict string `json:"verdict"`
			}
			if err := json.Unmarshal(record.Data, &d); err != nil || d.CallID == "" {
				t.Fatalf("journal has an uncorrelated tool event: %+v, %v", record, err)
			}
			if seen[d.CallID] == nil {
				seen[d.CallID] = make(map[event.Type]string)
			}
			if _, exists := seen[d.CallID][record.Type]; exists {
				t.Fatalf("duplicate %s for %s", record.Type, d.CallID)
			}
			seen[d.CallID][record.Type] = d.Verdict
		}
	}
	want := map[string]map[event.Type]string{
		"auto":     {event.ToolRequested: "", event.ToolCompleted: ""},
		"approved": {event.ToolRequested: "", event.PolicyDecided: "allow", event.ToolCompleted: ""},
	}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("journal call IDs and verdicts = %v, want %v", seen, want)
	}
}

func TestBrokerWithdrawsUnsupportedShellWhenServerResolvesRequest(t *testing.T) {
	root := t.TempDir()
	pending := make(chan broker.Pending, 1)
	b, err := broker.New(broker.Options{
		Engine: policy.NewEngine(), Notify: func(p broker.Pending) { pending <- p },
	})
	if err != nil {
		t.Fatal(err)
	}
	gate := b.Gate(broker.Binding{Workspace: policy.Workspace{Root: root, Policy: "strict"}})
	decided := make(chan runtime.Decision, 1)
	h := newHarness(t, Config{Workdir: "test", Gate: gateFunc(func(ctx context.Context, req runtime.ApprovalRequest) runtime.Decision {
		d := gate.Decide(ctx, req)
		decided <- d
		return d
	})}, nil)
	h.begin()
	h.send(turnAck)
	const command = `pwsh -Command 'git status --short'`
	h.send(`{"id":17,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread","turnId":"turn-1","itemId":"shell","command":"` + command + `"}}`)
	p := await(t, h.ctx, pending)
	if p.CallID != "shell" || p.Tool != "commandExecution.unparsed" || p.Command != command {
		t.Fatalf("unsupported shell did not escalate intact: %+v", p)
	}
	h.send(`{"method":"serverRequest/resolved","params":{"threadId":"thread","requestId":17}}`)
	if d := await(t, h.ctx, decided); d.Verdict != runtime.Deny || d.Reason != "withdrawn" {
		t.Fatalf("decision after server resolution = %+v", d)
	}
	if len(b.Pending()) != 0 || !errors.Is(b.Resolve(p.ID, true, "late", "human"), broker.ErrUnknownApproval) {
		t.Fatal("broker still accepts a decision for the resolved request")
	}
	h.conn.decisions.Wait()
	h.send(`{"id":18,"method":"probe"}`)
	h.expect(`{"id":18,"error":{"code":-32601,"message":"amase: probe is not supported"}}`)
}
