package workspace

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/runtime"
)

type task struct {
	manager *Manager
	repo    *repository
	info    TaskInfo
	session runtime.Session
	token   string

	ops          operationLock // serializes SendTurn with CloseTask
	sessionClose bool
	closeErr     error
	removed      bool
	drained      chan struct{}
	current      atomic.Int64 // the Claude HTTP hook reads this without taking mu
	pendingPin   atomic.Bool

	mu      sync.Mutex
	closing bool
	ended   bool
	broken  bool // a failed send can leave adapter and workspace turn counters apart
	active  *turnState
	turns   []*turnState
}

func (t *task) createWorktree(ctx context.Context, baseRef string) error {
	if err := t.repo.git.lock(ctx); err != nil {
		return err
	}
	defer t.repo.git.unlock()
	wt, err := t.manager.opts.Git.CreateWorktree(ctx, t.repo.path, t.info.ID, baseRef)
	if err != nil {
		return fmt.Errorf("workspace: create worktree: %w", err)
	}
	t.info.Worktree = wt
	t.emit(event.WorktreeCreated, 0, event.WorktreeData{Path: wt.Path, Branch: wt.Branch})
	return nil
}

func (t *task) startSession(ctx context.Context, spec TaskSpec, adapter runtime.Adapter) error {
	o := t.manager.opts
	ws := o.Policy
	ws.Root = t.info.Worktree.Path
	hooked := spec.Harness == runtime.Claude
	gate := o.Broker.Gate(broker.Binding{Repo: t.info.RepoID, Task: t.info.ID, Workspace: ws, Hooked: hooked})
	sessionSpec := runtime.SessionSpec{
		TaskID: t.info.ID, Harness: spec.Harness, Agent: spec.Agent,
		Workdir: t.info.Worktree.Path, Model: spec.Model, MaxUSD: spec.MaxUSD,
	}
	var token string
	if hooked {
		token = hooks.NewToken()
		sessionSpec.HookURL = hooks.URL(token, o.HookPort)
	}
	s, err := adapter.Start(ctx, sessionSpec, gate)
	if err != nil {
		return fmt.Errorf("workspace: start %s session: %w", spec.Harness, err)
	}
	if s == nil {
		return errors.New("workspace: adapter returned no session")
	}
	t.session = s
	t.info.Session, t.info.ProviderID = s.ID(), s.ProviderID()
	t.emit(event.SessionStarted, 0, event.SessionStartedData{
		ProviderID: t.info.ProviderID, Model: event.Clip(spec.Model, 1024),
	})
	if hooked {
		regErr := o.Hooks.Register(token, hooks.Binding{
			Repo: t.info.RepoID, Task: t.info.ID, Session: t.info.Session, Workspace: ws,
			Turn: func() int { return int(t.current.Load()) },
		})
		if regErr != nil {
			// Even a failed binding needs a reader so Close can drain the adapter.
			go t.run()
			return fmt.Errorf("workspace: register session hook: %w", regErr)
		}
		t.token = token
	}
	go t.run()
	return nil
}

func (t *task) abortCreate(ctx context.Context, err error) error {
	// Startup may fail because its request was cancelled. Cleanup must still
	// close the child and remove the worktree it never handed to the caller.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if closeErr := t.close(cleanup, true); closeErr != nil {
		return errors.Join(err, fmt.Errorf("workspace: clean up task %s: %w", t.info.ID, closeErr))
	}
	return err
}

func (t *task) isClosed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closing || t.ended || t.broken
}

func (t *task) close(ctx context.Context, removeWorktree bool) error {
	if err := t.ops.lock(ctx); err != nil {
		return err
	}
	defer t.ops.unlock()
	t.mu.Lock()
	t.closing = true
	t.mu.Unlock()
	if t.session != nil {
		if !t.sessionClose {
			t.closeErr = t.session.Close(ctx)
			t.sessionClose = true
		}
		if err := wait(ctx, t.drained); err != nil {
			return errors.Join(t.closeErr, err)
		}
	}
	if removeWorktree && !t.removed {
		if err := t.removeWorktree(ctx); err != nil {
			return errors.Join(t.closeErr, err)
		}
	}
	return t.closeErr
}

func (t *task) removeWorktree(ctx context.Context) error {
	if err := t.repo.git.lock(ctx); err != nil {
		return err
	}
	defer t.repo.git.unlock()
	wt := t.info.Worktree
	// Keep the task branch and refs/amase checkpoints for the audit trail.
	if err := t.manager.opts.Git.RemoveWorktree(ctx, wt, false); err != nil {
		return fmt.Errorf("workspace: remove worktree: %w", err)
	}
	t.removed = true
	t.emit(event.WorktreeRemoved, 0, event.WorktreeData{Path: wt.Path, Branch: wt.Branch})
	return nil
}
