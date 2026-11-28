package workspace_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/workspace"
)

func TestConcurrentTasksPersistInOrder(t *testing.T) {
	started := make(chan runtime.SessionSpec, 2)
	release := make(chan struct{})
	makeAdapter := func(harness runtime.Harness) scriptAdapter {
		return scriptAdapter{harness: harness, start: func(ctx context.Context, spec runtime.SessionSpec, gate runtime.Gate) (runtime.Session, error) {
			started <- spec
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			s := newSession(spec)
			s.send = func(s *scriptSession, prompt string) (int, error) {
				if err := os.WriteFile(filepath.Join(spec.Workdir, "task-output.txt"), []byte(prompt), 0o600); err != nil {
					return 0, err
				}
				d := gate.Decide(ctx, runtime.ApprovalRequest{
					SessionID: s.ID(), CallID: "call", Tool: "read", Turn: s.turn, Source: runtime.SourceACP,
				})
				if d.Verdict != runtime.Allow {
					return 0, fmt.Errorf("read policy = %+v", d)
				}
				s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusOK, CostUSD: 0.01})
				return s.turn, nil
			}
			return s, nil
		}}
	}
	r := newRig(t, map[runtime.Harness]runtime.Adapter{
		runtime.Codex: makeAdapter(runtime.Codex), runtime.ACP: makeAdapter(runtime.ACP),
	}, nil)
	if _, err := r.manager.CreateTask(r.ctx, workspace.TaskSpec{Repo: r.repo, Harness: runtime.Codex}); !errors.Is(err, workspace.ErrRepoNotRegistered) {
		t.Fatalf("unregistered CreateTask = %v", err)
	}
	repoID := r.register(t)
	if got := r.register(t); got != repoID {
		t.Fatalf("register twice = %q and %q", repoID, got)
	}

	type taskStart struct {
		info workspace.TaskInfo
		err  error
	}
	created := make(chan taskStart, 2)
	for _, harness := range []runtime.Harness{runtime.Codex, runtime.ACP} {
		go func() {
			info, err := r.manager.CreateTask(r.ctx, workspace.TaskSpec{
				Repo: r.repo, Harness: harness, Agent: "test-agent", Prompt: string(harness), Model: "test-model", MaxUSD: 0.17,
			})
			created <- taskStart{info: info, err: err}
		}()
	}
	first, second := receive(t, r.ctx, started), receive(t, r.ctx, started)
	if first.TaskID == second.TaskID || first.Workdir == second.Workdir {
		t.Fatalf("task paths are not isolated: %+v, %+v", first, second)
	}
	for _, spec := range []runtime.SessionSpec{first, second} {
		if spec.HookURL != "" || spec.MaxUSD != 0.17 || spec.Model != "test-model" || spec.Agent != "test-agent" {
			t.Fatalf("adapter received wrong configuration: %+v", spec)
		}
	}
	close(release)

	var ids []string
	for range 2 {
		result := receive(t, r.ctx, created)
		if result.err != nil {
			t.Fatal(result.err)
		}
		info := result.info
		ids = append(ids, info.ID)
		if info.RepoID != repoID || info.Session == "" || info.ProviderID == "" {
			t.Fatalf("task info = %+v", info)
		}
		if got := r.waitTurn(t, info.ID, 1); got.Status != runtime.StatusOK || got.CostUSD != 0.01 {
			t.Fatalf("WaitTurn = %+v", got)
		}
		events := r.recorder.taskEvents(info.ID)
		assertTypes(t, events, event.TaskCreated, event.WorktreeCreated, event.SessionStarted, event.TurnStarted,
			event.CheckpointSaved, event.PolicyDecided, event.CheckpointSaved, event.TurnCompleted)
		for i, e := range events {
			if e.Repo != repoID || i >= 2 && e.Session != info.Session || i >= 3 && e.Turn != 1 {
				t.Fatalf("bad event correlation: %+v", e)
			}
		}
		var pre, post event.CheckpointSavedData
		decode(t, events[4], &pre)
		decode(t, events[6], &post)
		if pre.Phase != "pre" || post.Phase != "post" || pre.Tree == post.Tree || pre.Commit == post.Commit {
			t.Fatalf("bad snapshots: %+v, %+v", pre, post)
		}
		if r.receipts.First(info.Session, "call") {
			t.Fatal("the broker did not remember the call receipt")
		}
		if err := r.manager.CloseTask(r.ctx, info.ID, true); err != nil {
			t.Fatal(err)
		}
		if !r.receipts.First(info.Session, "call") {
			t.Fatal("session close did not release the broker's receipt deduplication state")
		}
		if err := r.manager.CloseTask(r.ctx, info.ID, true); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(info.Worktree.Path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("worktree remains after close: %v", err)
		}
		for _, phase := range []string{"pre", "post"} {
			ref := gitws.TurnRef(info.Session, 1, phase)
			if _, err := r.git.Git.Run(r.ctx, r.repo, nil, "rev-parse", "--verify", ref); err != nil {
				t.Fatalf("hidden checkpoint was removed: %v", err)
			}
		}
		closedEvents := r.recorder.taskEvents(info.ID)
		assertTypes(t, closedEvents[len(events):], event.SessionEnded, event.WorktreeRemoved)
	}

	if err := r.manager.Close(r.ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.recorder.Close(r.ctx); err != nil {
		t.Fatal(err)
	}
	state := r.recorder.State()
	if len(state.Repos) != 1 || r.recorder.Stats().Receipts != 2 {
		t.Fatalf("state repos = %v or receipt stats = %+v", state.Repos, r.recorder.Stats())
	}
	for _, id := range ids {
		task := state.Tasks[id]
		if task == nil || !task.Removed || len(task.Turns) != 1 || len(task.Turns[0].Checkpoints) != 2 || task.Usage.CostUSD != 0.01 {
			t.Fatalf("committed task = %+v", task)
		}
	}
}

func TestSendFailureAndStreamEnd(t *testing.T) {
	for _, tc := range []struct {
		name string
		send func(*scriptSession, string) (int, error)
		stop string
	}{
		{"send error wins over adapter completion", func(s *scriptSession, _ string) (int, error) {
			s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusError})
			return 0, errors.New("pipe write failed")
		}, "send_failed"},
		{"wrong turn number", func(s *scriptSession, _ string) (int, error) {
			return s.turn + 1, nil
		}, "send_failed"},
		{"event stream closes", func(s *scriptSession, _ string) (int, error) {
			s.emit(runtime.Event{Kind: runtime.SessionError, Text: "stream ended early"})
			_ = s.Close(context.Background())
			return s.turn, nil
		}, "session_closed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var spec runtime.SessionSpec
			adapter := scriptAdapter{harness: runtime.Codex, start: func(_ context.Context, s runtime.SessionSpec, _ runtime.Gate) (runtime.Session, error) {
				spec = s
				session := newSession(s)
				session.send = tc.send
				return session, nil
			}}
			r := newRig(t, map[runtime.Harness]runtime.Adapter{runtime.Codex: adapter}, nil)
			r.register(t)
			info, err := r.manager.CreateTask(r.ctx, workspace.TaskSpec{Repo: r.repo, Harness: runtime.Codex, Prompt: "a turn"})
			if tc.stop == "send_failed" {
				if err == nil {
					t.Fatal("CreateTask accepted a failed send")
				}
				if _, err := os.Stat(spec.Workdir); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("failed task retained worktree: %v", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				result := r.waitTurn(t, info.ID, 1)
				if result.Status != runtime.StatusError || result.StopReason != tc.stop || result.Error != "stream ended early" {
					t.Fatalf("WaitTurn = %+v", result)
				}
				if err := r.manager.CloseTask(r.ctx, info.ID, false); err != nil {
					t.Fatal(err)
				}
			}
			var finished int
			for _, ev := range r.recorder.taskEvents(spec.TaskID) {
				if ev.Type == event.TurnCompleted {
					finished++
					var d event.TurnCompletedData
					decode(t, ev, &d)
					if d.Status != runtime.StatusError || d.StopReason != tc.stop {
						t.Fatalf("completion = %+v", d)
					}
				}
			}
			if finished != 1 {
				t.Fatalf("completion count = %d", finished)
			}
		})
	}
}

func receive[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		var zero T
		return zero
	}
}

func assertTypes(t *testing.T, events []event.Envelope, want ...event.Type) {
	t.Helper()
	var got []event.Type
	for _, ev := range events {
		got = append(got, ev.Type)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("event sequence = %v, want %v", got, want)
	}
}

func decode(t *testing.T, ev event.Envelope, v any) {
	t.Helper()
	if err := json.Unmarshal(ev.Data, v); err != nil {
		t.Fatal(err)
	}
}
