// Package workspace runs governed sessions in isolated task worktrees.
// Its TurnCompleted events use an empty stop reason for success, interrupted
// for an interrupt, and runtime_error, session_closed, send_failed, or
// checkpoint_failed for failures.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
)

type Store interface {
	Emit(e event.Envelope) bool
	Receipt(v any) bool
	State() store.State
}

type Options struct {
	Store    Store
	Git      *gitws.Manager
	Broker   *broker.Broker
	Hooks    *hooks.Server
	HookPort int
	Adapters map[runtime.Harness]runtime.Adapter
	Policy   policy.Workspace
	LoadPin  func(root string) (hooks.Pin, error)
	Logger   *slog.Logger
}

type TaskSpec struct {
	Repo    string
	Harness runtime.Harness
	Agent   string
	Model   string
	Prompt  string
	BaseRef string
	MaxUSD  float64
	Group   string
	Issue   *event.IssueRef
}

type TaskInfo struct {
	ID, RepoID, Session, ProviderID string
	Harness                         runtime.Harness
	Worktree                        gitws.Worktree
}

type TurnResult struct {
	Turn                      int
	Status, StopReason, Error string
	CostUSD                   float64
}

var (
	ErrUnknownTask       = errors.New("workspace: unknown task")
	ErrRepoNotRegistered = errors.New("workspace: repository is not registered")
	errClosed            = errors.New("workspace: manager is closed")
	errSessionClosed     = errors.New("workspace: session is closed")
	errTurnInProgress    = errors.New("workspace: a turn is already running")
)

type Manager struct {
	opts Options

	mu            sync.Mutex
	repos         map[string]*repository
	tasks         map[string]*task
	closed        bool
	creating      int
	creationsDone chan struct{}
}

type repository struct {
	path string
	git  operationLock
}

// operationLock serializes slow operations while letting a queued caller
// leave when its context ends.
type operationLock chan struct{}

func (l operationLock) lock(ctx context.Context) error {
	select {
	case l <- struct{}{}:
		if err := ctx.Err(); err != nil {
			l.unlock()
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l operationLock) unlock() { <-l }

func New(o Options) (*Manager, error) {
	if o.Store == nil || o.Git == nil || o.Broker == nil {
		return nil, errors.New("workspace: store, git manager, and broker are required")
	}
	adapters := make(map[runtime.Harness]runtime.Adapter, len(o.Adapters))
	for harness, adapter := range o.Adapters {
		if adapter == nil || adapter.Harness() != harness {
			return nil, fmt.Errorf("workspace: invalid adapter for %q", harness)
		}
		adapters[harness] = adapter
	}
	if adapters[runtime.Claude] != nil && (o.Hooks == nil || o.HookPort < 1 || o.HookPort > 65535) {
		return nil, errors.New("workspace: Claude requires a hook server and a valid port")
	}
	o.Adapters = adapters
	if o.LoadPin == nil {
		o.LoadPin = hooks.LoadPin
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	m := &Manager{
		opts: o, repos: make(map[string]*repository), tasks: make(map[string]*task),
		creationsDone: make(chan struct{}),
	}
	for id, path := range o.Store.State().Repos {
		m.repos[id] = &repository{path: path, git: make(operationLock, 1)}
	}
	return m, nil
}

func (m *Manager) RegisterRepo(ctx context.Context, path string) (string, error) {
	top, err := m.opts.Git.Toplevel(ctx, path)
	if err != nil {
		return "", fmt.Errorf("workspace: resolve repository: %w", err)
	}
	id := paths.RepoID(top)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return "", errClosed
	}
	if _, registered := m.repos[id]; !registered {
		m.emit(event.RepoRegistered, id, "", "", 0, event.RepoRegisteredData{RepoID: id, Path: top})
		m.repos[id] = &repository{path: top, git: make(operationLock, 1)}
	}
	return id, nil
}

func (m *Manager) CreateTask(ctx context.Context, spec TaskSpec) (TaskInfo, error) {
	top, err := m.opts.Git.Toplevel(ctx, spec.Repo)
	if err != nil {
		return TaskInfo{}, fmt.Errorf("workspace: resolve repository: %w", err)
	}
	task := &task{
		manager: m, ops: make(operationLock, 1), drained: make(chan struct{}),
		info: TaskInfo{ID: event.NewID("tsk"), RepoID: paths.RepoID(top), Harness: spec.Harness},
	}
	if err := m.beginCreate(task); err != nil {
		return TaskInfo{}, err
	}
	defer m.endCreate()
	adapter := m.opts.Adapters[spec.Harness]
	if adapter == nil {
		return TaskInfo{}, fmt.Errorf("workspace: no adapter for %q", spec.Harness)
	}
	if strings.HasPrefix(spec.BaseRef, "-") {
		return TaskInfo{}, errors.New("workspace: base ref cannot begin with a dash")
	}
	baseRef := spec.BaseRef
	if baseRef == "" {
		baseRef = "HEAD"
	}
	task.emit(event.TaskCreated, 0, event.TaskCreatedData{
		TaskID: task.info.ID, RepoID: task.info.RepoID, Harness: string(spec.Harness), Agent: event.Clip(spec.Agent, 1024),
		BaseRef: event.Clip(baseRef, 1024), Prompt: journalText(spec.Prompt),
		Group: spec.Group, Issue: spec.Issue,
	})
	if err := task.createWorktree(ctx, baseRef); err != nil {
		return TaskInfo{}, err
	}
	if err := task.startSession(ctx, spec, adapter); err != nil {
		return TaskInfo{}, task.abortCreate(ctx, err)
	}
	if _, err := task.sendTurn(ctx, spec.Prompt); err != nil {
		return TaskInfo{}, task.abortCreate(ctx, err)
	}

	m.mu.Lock()
	m.tasks[task.info.ID] = task
	m.mu.Unlock()
	return task.info, nil
}

func (m *Manager) beginCreate(t *task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errClosed
	}
	t.repo = m.repos[t.info.RepoID]
	if t.repo == nil {
		return ErrRepoNotRegistered
	}
	m.creating++
	return nil
}

func (m *Manager) endCreate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.creating--
	if m.closed && m.creating == 0 {
		close(m.creationsDone)
	}
}

func (m *Manager) lookup(taskID string) (*task, error) {
	m.mu.Lock()
	t := m.tasks[taskID]
	m.mu.Unlock()
	if t == nil {
		return nil, ErrUnknownTask
	}
	return t, nil
}

func (m *Manager) SendTurn(ctx context.Context, taskID, prompt string) (int, error) {
	t, err := m.lookup(taskID)
	if err != nil {
		return 0, err
	}
	return t.sendTurn(ctx, prompt)
}

func (m *Manager) Interrupt(ctx context.Context, taskID string) error {
	t, err := m.lookup(taskID)
	if err != nil {
		return err
	}
	if t.isClosed() {
		return errSessionClosed
	}
	return t.session.Interrupt(ctx)
}

func (m *Manager) WaitTurn(ctx context.Context, taskID string, turn int) (TurnResult, error) {
	t, err := m.lookup(taskID)
	if err != nil {
		return TurnResult{}, err
	}
	return t.waitTurn(ctx, turn)
}

func (m *Manager) CloseTask(ctx context.Context, taskID string, removeWorktree bool) error {
	t, err := m.lookup(taskID)
	if err != nil {
		return err
	}
	return t.close(ctx, removeWorktree)
}

func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		if m.creating == 0 {
			close(m.creationsDone)
		}
	}
	m.mu.Unlock()
	m.opts.Broker.Close()

	// Close owns every task admitted before shutdown, including one whose
	// adapter was still starting when Close was called.
	if err := wait(ctx, m.creationsDone); err != nil {
		return err
	}
	m.mu.Lock()
	tasks := make([]*task, 0, len(m.tasks))
	for _, t := range m.tasks {
		tasks = append(tasks, t)
	}
	m.mu.Unlock()
	results := make(chan error, len(tasks))
	for _, t := range tasks {
		go func() {
			err := t.close(ctx, false)
			if err != nil {
				err = fmt.Errorf("close task %s: %w", t.info.ID, err)
			}
			results <- err
		}()
	}
	var err error
	for range tasks {
		err = errors.Join(err, <-results)
	}
	return err
}

func wait(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
