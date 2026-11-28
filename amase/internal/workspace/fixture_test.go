package workspace_test

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/demo"
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
	"github.com/its-aryansingh/amase/internal/workspace"
)

type scriptAdapter struct {
	harness runtime.Harness
	start   func(context.Context, runtime.SessionSpec, runtime.Gate) (runtime.Session, error)
}

func (a scriptAdapter) Harness() runtime.Harness { return a.harness }

func (a scriptAdapter) Start(ctx context.Context, s runtime.SessionSpec, g runtime.Gate) (runtime.Session, error) {
	return a.start(ctx, s, g)
}

type scriptSession struct {
	id        string
	events    chan runtime.Event
	closeOnce sync.Once
	turn      int
	send      func(*scriptSession, string) (int, error)
	interrupt func() error
}

func newSession(s runtime.SessionSpec) *scriptSession {
	return &scriptSession{id: "ses_" + s.TaskID, events: make(chan runtime.Event, 16)}
}

func (s *scriptSession) ID() string                   { return s.id }
func (s *scriptSession) ProviderID() string           { return "provider-" + s.id }
func (s *scriptSession) Events() <-chan runtime.Event { return s.events }

func (s *scriptSession) SendTurn(_ context.Context, prompt string) (int, error) {
	s.turn++
	s.emit(runtime.Event{Kind: runtime.TurnStarted})
	return s.send(s, prompt)
}

func (s *scriptSession) emit(ev runtime.Event) {
	ev.Turn = s.turn
	s.events <- ev
}

func (s *scriptSession) Interrupt(context.Context) error {
	if s.interrupt != nil {
		return s.interrupt()
	}
	return nil
}

func (s *scriptSession) Close(context.Context) error {
	s.closeOnce.Do(func() { close(s.events) })
	return nil
}

type recordingStore struct {
	*store.Store
	mu     sync.Mutex
	events []event.Envelope
}

func (r *recordingStore) Emit(ev event.Envelope) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
	return r.Store.Emit(ev)
}

func (r *recordingStore) taskEvents(id string) []event.Envelope {
	r.mu.Lock()
	defer r.mu.Unlock()
	var events []event.Envelope
	for _, ev := range r.events {
		if ev.Task == id {
			events = append(events, ev)
		}
	}
	return events
}

type rig struct {
	ctx      context.Context
	repo     string
	manager  *workspace.Manager
	hooks    *hooks.Server
	recorder *recordingStore
	git      *gitws.Manager
	receipts *hooks.ReceiptSet
}

func newRig(t *testing.T, adapters map[runtime.Harness]runtime.Adapter, customize func(*workspace.Options)) rig {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	t.Cleanup(cancel)
	root := t.TempDir()
	layout := paths.Layout{Root: filepath.Join(root, "state")}
	st, _, err := store.Open(store.Options{Layout: layout, NoFsync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	j := &recordingStore{Store: st}
	receipts := hooks.NewReceiptSet()
	engine := policy.NewEngine()
	b, err := broker.New(broker.Options{Engine: engine, Recorder: j, Receipts: receipts})
	if err != nil {
		t.Fatal(err)
	}
	h, err := hooks.New(hooks.Options{
		Engine: engine, Recorder: j, Receipts: receipts, Attrition: hooks.DetectAttrition, Pinner: hooks.NewPinner(nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	git := gitws.NewManager(layout.Worktrees(), layout.NoHooks())
	repo := filepath.Join(root, "demo")
	if _, err := demo.Create(ctx, repo, layout.NoHooks()); err != nil {
		t.Fatal(err)
	}
	opt := workspace.Options{Store: j, Git: git, Broker: b, Hooks: h, HookPort: 19000, Adapters: adapters}
	if customize != nil {
		customize(&opt)
	}
	m, err := workspace.New(opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := m.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return rig{ctx: ctx, repo: repo, manager: m, hooks: h, recorder: j, git: git, receipts: receipts}
}

func (r rig) register(t *testing.T) string {
	t.Helper()
	id, err := r.manager.RegisterRepo(r.ctx, filepath.Join(r.repo, "calc"))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (r rig) create(t *testing.T, harness runtime.Harness, prompt string) workspace.TaskInfo {
	t.Helper()
	info, err := r.manager.CreateTask(r.ctx, workspace.TaskSpec{Repo: r.repo, Harness: harness, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func (r rig) waitTurn(t *testing.T, id string, n int) workspace.TurnResult {
	t.Helper()
	res, err := r.manager.WaitTurn(r.ctx, id, n)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
