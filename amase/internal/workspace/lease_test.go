package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/gitws"
)

func TestLockIdleWorktree(t *testing.T) {
	for _, tc := range []struct {
		name    string
		closed  bool
		active  bool
		removed bool
		id      string
		want    error
	}{
		{name: "idle", id: "task"},
		{name: "running", id: "task", active: true, want: ErrTurnInProgress},
		{name: "removed", id: "task", removed: true, want: ErrWorktreeRemoved},
		{name: "shutdown", id: "task", closed: true, want: ErrManagerClosed},
		{name: "unknown", id: "missing", want: ErrUnknownTask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, task := leaseFixture()
			m.closed, task.removed = tc.closed, tc.removed
			if tc.active {
				task.active = &turnState{}
			}
			wt, release, err := m.LockIdleWorktree(t.Context(), tc.id)
			if !errors.Is(err, tc.want) {
				t.Fatalf("lock error = %v, want %v", err, tc.want)
			}
			if tc.want != nil {
				if release != nil || len(task.ops) != 0 || len(task.repo.git) != 0 {
					t.Fatal("failed lease held a lock")
				}
				return
			}
			if wt != task.info.Worktree || release == nil {
				t.Fatalf("got worktree %+v without its lease", wt)
			}
			if len(task.ops) != 1 || len(task.repo.git) != 1 {
				t.Fatal("lease must hold both task and repository locks")
			}
			release()
			if len(task.ops) != 0 || len(task.repo.git) != 0 {
				t.Fatal("release left a lock held")
			}
		})
	}
}

func TestLockIdleWorktreeCanceledWhileRepositoryLocked(t *testing.T) {
	m, task := leaseFixture()
	if err := task.repo.git.lock(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer task.repo.git.unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	_, release, err := m.LockIdleWorktree(ctx, "task")
	if !errors.Is(err, context.DeadlineExceeded) || release != nil {
		t.Fatalf("lease error = %v, want deadline with no lease", err)
	}
	if len(task.ops) != 0 || len(task.repo.git) != 1 {
		t.Fatal("canceling a lease left the task locked or unlocked the repository")
	}
}

func TestLockIdleWorktreeReportsRunningWhileSendHoldsTaskLock(t *testing.T) {
	m, task := leaseFixture()
	if err := task.ops.lock(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer task.ops.unlock()
	task.active = &turnState{}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, release, err := m.LockIdleWorktree(ctx, "task")
	if !errors.Is(err, ErrTurnInProgress) || release != nil {
		t.Fatalf("lease error = %v, want running turn with no lease", err)
	}
}

func leaseFixture() (*Manager, *task) {
	t := &task{
		info: TaskInfo{ID: "task", Worktree: gitws.Worktree{Path: "worktree", TaskID: "task"}},
		ops:  make(operationLock, 1),
		repo: &repository{git: make(operationLock, 1)},
	}
	m := &Manager{tasks: map[string]*task{t.info.ID: t}}
	return m, t
}
