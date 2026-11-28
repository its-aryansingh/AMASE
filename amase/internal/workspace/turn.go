package workspace

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/runtime"
)

type turnState struct {
	n       int
	started time.Time
	sent    chan struct{}
	sendErr error // published by closing sent
	finish  sync.Once
	done    chan struct{}
	result  TurnResult // published by closing done
}

func (t *task) sendTurn(ctx context.Context, prompt string) (int, error) {
	if err := t.ops.lock(ctx); err != nil {
		return 0, err
	}
	defer t.ops.unlock()

	t.manager.mu.Lock()
	closed := t.manager.closed
	t.manager.mu.Unlock()
	if closed {
		return 0, errClosed
	}
	t.mu.Lock()
	switch {
	case t.ended || t.closing || t.broken:
		t.mu.Unlock()
		return 0, errSessionClosed
	case t.active != nil:
		t.mu.Unlock()
		return 0, errTurnInProgress
	}
	n := len(t.turns) + 1
	t.mu.Unlock()

	cp, err := t.snapshot(ctx, n, "pre")
	if err != nil {
		return 0, err
	}
	pin := t.takePin()
	if pin.Context != "" {
		prompt = pin.Context + "\n\n" + prompt
	}
	turn := &turnState{n: n, started: time.Now(), sent: make(chan struct{}), done: make(chan struct{})}
	t.mu.Lock()
	if t.ended {
		t.mu.Unlock()
		return 0, errSessionClosed
	}
	if err := ctx.Err(); err != nil {
		if pin.Context != "" {
			t.pendingPin.Store(true)
		}
		t.mu.Unlock()
		return 0, err
	}
	t.active = turn
	t.turns = append(t.turns, turn)
	if pin.Context != "" {
		t.emit(event.PinInjected, n, event.PinInjectedData{BundleSHA256: pin.BundleSHA256, TokensEst: pin.TokensEst})
	}
	t.emit(event.TurnStarted, n, event.TurnStartedData{Prompt: journalText(prompt)})
	t.emitCheckpoint(n, "pre", cp)
	t.current.Store(int64(n))
	t.mu.Unlock()

	got, err := t.session.SendTurn(ctx, prompt)
	if err == nil && got != n {
		err = fmt.Errorf("adapter returned turn %d, want %d", got, n)
	}
	if err != nil {
		turn.sendErr = fmt.Errorf("workspace: send turn %d: %w", n, err)
		t.mu.Lock()
		t.broken = true
		t.mu.Unlock()
	}
	close(turn.sent)
	if turn.sendErr != nil {
		t.finishTurn(turn, TurnResult{})
		return 0, turn.sendErr
	}
	return n, nil
}

func (t *task) takePin() hooks.Pin {
	if !t.pendingPin.Swap(false) {
		return hooks.Pin{}
	}
	pin, err := t.manager.opts.LoadPin(t.info.Worktree.Path)
	if err != nil {
		// A parser error can include invariants from the prompt context.
		t.manager.opts.Logger.Warn("could not load constraint pin", "task", t.info.ID)
		return hooks.Pin{}
	}
	return pin
}

func (t *task) waitTurn(ctx context.Context, n int) (TurnResult, error) {
	t.mu.Lock()
	if n < 1 || n > len(t.turns) {
		t.mu.Unlock()
		return TurnResult{}, fmt.Errorf("workspace: unknown turn %d", n)
	}
	turn := t.turns[n-1]
	t.mu.Unlock()
	if err := wait(ctx, turn.done); err != nil {
		return TurnResult{}, err
	}
	return turn.result, nil
}

func (t *task) finishTurn(turn *turnState, result TurnResult) {
	// Adapters may report a terminal event before SendTurn returns. The send
	// outcome owns the result if writing the prompt failed.
	<-turn.sent
	turn.finish.Do(func() {
		duration := time.Since(turn.started).Milliseconds()
		result.Turn = turn.n
		if turn.sendErr != nil {
			result = TurnResult{Turn: turn.n, Status: runtime.StatusError, StopReason: "send_failed", Error: turn.sendErr.Error()}
		} else {
			t.savePostCheckpoint(turn.n, &result)
		}
		t.emit(event.TurnCompleted, turn.n, event.TurnCompletedData{
			Status: result.Status, StopReason: result.StopReason, DurationMs: duration, CostUSD: result.CostUSD,
		})

		t.mu.Lock()
		t.active = nil
		turn.result = result
		close(turn.done)
		t.mu.Unlock()
	})
}

func (t *task) savePostCheckpoint(n int, result *TurnResult) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cp, err := t.snapshot(ctx, n, "post")
	if err == nil {
		t.emitCheckpoint(n, "post", cp)
		return
	}
	if result.Error == "" {
		result.Error = err.Error()
	} else {
		result.Error += "\n" + err.Error()
	}
	if result.Status == runtime.StatusOK {
		result.Status, result.StopReason = runtime.StatusError, "checkpoint_failed"
	}
}

func (t *task) snapshot(ctx context.Context, n int, phase string) (gitws.Checkpoint, error) {
	if err := t.repo.git.lock(ctx); err != nil {
		return gitws.Checkpoint{}, err
	}
	defer t.repo.git.unlock()
	cp, err := t.manager.opts.Git.Snapshot(ctx, t.info.Worktree, gitws.TurnRef(t.info.Session, n, phase))
	if err != nil {
		return gitws.Checkpoint{}, fmt.Errorf("workspace: save %s checkpoint for turn %d: %w", phase, n, err)
	}
	return cp, nil
}

func (t *task) emitCheckpoint(n int, phase string, cp gitws.Checkpoint) {
	t.emit(event.CheckpointSaved, n, event.CheckpointSavedData{
		Phase: phase, Ref: cp.Ref, Commit: cp.Commit, Tree: cp.Tree,
	})
}
