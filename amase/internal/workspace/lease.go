package workspace

import (
	"context"
	"errors"

	"github.com/its-aryansingh/amase/internal/gitws"
)

var (
	// ErrManagerClosed reports that the workspace is shutting down.
	ErrManagerClosed = errClosed
	// ErrSessionClosed reports that a task's session can no longer accept turns.
	ErrSessionClosed = errSessionClosed
	// ErrTurnInProgress reports that a task already has an active turn.
	ErrTurnInProgress = errTurnInProgress
	// ErrWorktreeRemoved reports that the task's worktree was removed.
	ErrWorktreeRemoved = errors.New("workspace: task worktree was removed")
)

// LockIdleWorktree returns a task's worktree while excluding turn starts,
// worktree removal, and other workspace Git operations in its repository.
// The caller must call release exactly once on success.
func (m *Manager) LockIdleWorktree(ctx context.Context, taskID string) (wt gitws.Worktree, release func(), err error) {
	t, err := m.lookup(taskID)
	if err != nil {
		return gitws.Worktree{}, nil, err
	}
	// A live turn may still be waiting for its adapter to acknowledge the send.
	if t.activeTurn() != nil {
		return gitws.Worktree{}, nil, ErrTurnInProgress
	}
	if err := t.ops.lock(ctx); err != nil {
		return gitws.Worktree{}, nil, err
	}

	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	switch {
	case closed:
		err = ErrManagerClosed
	case t.activeTurn() != nil:
		err = ErrTurnInProgress
	case t.removed:
		err = ErrWorktreeRemoved
	default:
		err = t.repo.git.lock(ctx)
	}
	if err != nil {
		t.ops.unlock()
		return gitws.Worktree{}, nil, err
	}
	return t.info.Worktree, func() {
		t.repo.git.unlock()
		t.ops.unlock()
	}, nil
}
