package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/api"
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

func TestCommandError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
		code string
	}{
		{"unknown task", workspace.ErrUnknownTask, http.StatusNotFound, "not_found"},
		{"unknown repository", workspace.ErrRepoNotRegistered, http.StatusBadRequest, "unknown_repo"},
		{"turn running", workspace.ErrTurnInProgress, http.StatusConflict, "turn_in_progress"},
		{"closed session", workspace.ErrSessionClosed, http.StatusConflict, "session_closed"},
		{"shutdown", workspace.ErrManagerClosed, http.StatusServiceUnavailable, "not_ready"},
		{"removed worktree", workspace.ErrWorktreeRemoved, http.StatusNotFound, "rewind_unavailable"},
		{"canceled", context.Canceled, http.StatusRequestTimeout, "request_canceled"},
		{"deadline", context.DeadlineExceeded, http.StatusGatewayTimeout, "deadline_exceeded"},
		{"unexpected failure", errors.New("private detail"), http.StatusInternalServerError, "internal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := commandError(fmt.Errorf("private detail: %w", tc.err))
			got := assertCommandError(t, err, tc.want, tc.code)
			if strings.Contains(got.Message, "private detail") || (tc.want == 500 && got.Message != "internal error") {
				t.Fatalf("unexpected public error message %q", got.Message)
			}
		})
	}
	if err := commandError(nil); err != nil {
		t.Fatalf("mapped success to %v", err)
	}
}

func TestWorkspaceCommandsDecide(t *testing.T) {
	ctx := commandTestContext(t)
	pending := make(chan broker.Pending, 1)
	b, err := broker.New(broker.Options{Engine: escalatingCommandEngine{}, Notify: func(p broker.Pending) { pending <- p }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	journal := commandState{store.State{Approvals: map[string]*store.Approval{
		"approved": {State: event.StateApproved}, "denied": {State: event.StateDenied},
		"timed-out": {State: event.StateTimedOut}, "expired": {State: event.StateExpired},
		"pending": {State: event.StatePending},
	}}}
	c := &workspaceCommands{broker: b, journal: journal}
	for _, tc := range []struct {
		id     string
		status int
		code   string
	}{
		{"approved", 409, "already_resolved"}, {"denied", 409, "already_resolved"},
		{"timed-out", 409, "already_resolved"}, {"expired", 404, "not_found"},
		{"unknown", 404, "not_found"}, {"pending", 404, "not_found"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			assertCommandError(t, c.Decide(ctx, tc.id, "allow", ""), tc.status, tc.code)
		})
	}
	for _, verdict := range []runtime.Verdict{runtime.Allow, runtime.Deny} {
		t.Run(string(verdict), func(t *testing.T) {
			outcome := make(chan runtime.Decision, 1)
			go func() {
				outcome <- b.Gate(broker.Binding{}).Decide(ctx, runtime.ApprovalRequest{Tool: "test", Turn: 1})
			}()
			p := commandReceive(t, ctx, pending)
			results := make(chan error, 2)
			for range 2 {
				go func() { results <- c.Decide(ctx, p.ID, string(verdict), "reviewed") }()
			}
			first, second := commandReceive(t, ctx, results), commandReceive(t, ctx, results)
			if first != nil && second != nil || first == nil && second == nil {
				t.Fatalf("concurrent decisions = %v and %v, want one success", first, second)
			}
			assertCommandError(t, errors.Join(first, second), http.StatusConflict, "already_resolved")
			got := commandReceive(t, ctx, outcome)
			if got.Verdict != verdict || got.Reason != "reviewed" || got.DecidedBy != "human" {
				t.Fatalf("approval outcome = %+v", got)
			}
		})
	}
}

func TestWorkspaceCommandsDiff(t *testing.T) {
	ctx := commandTestContext(t)
	root := t.TempDir()
	git := gitws.NewManager(filepath.Join(root, "wt"), filepath.Join(root, "nohooks"))
	repo := commandRepo(t, ctx, git, root)
	wt, err := git.CreateWorktree(ctx, repo, "task", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func(turn int, phase string) {
		t.Helper()
		if _, err := git.Snapshot(ctx, wt, gitws.TurnRef("old-session", turn, phase)); err != nil {
			t.Fatal(err)
		}
	}
	snapshot(1, "pre")
	writeCommandFile(t, filepath.Join(wt.Path, "addition.txt"), "checkpoint change\n")
	snapshot(1, "post")
	snapshot(2, "pre")
	snapshot(2, "post-crash")
	snapshot(3, "post")
	if err := git.RemoveWorktree(ctx, wt, false); err != nil {
		t.Fatal(err)
	}
	c := &workspaceCommands{git: git, journal: commandState{store.State{
		Repos: map[string]string{"repo": repo},
		Tasks: map[string]*store.Task{wt.TaskID: {RepoID: "repo", Session: "new-session", Removed: true, Turns: []*store.Turn{
			{N: 1, Session: "old-session"}, {N: 2, Session: "old-session"}, {N: 3, Session: "old-session"},
		}}},
	}}}
	for _, tc := range []struct {
		name, taskID string
		turn         int
		code         string
	}{
		{"historical session", wt.TaskID, 1, ""},
		{"post-crash only", wt.TaskID, 2, "diff_unavailable"},
		{"missing pre", wt.TaskID, 3, "diff_unavailable"},
		{"unknown turn", wt.TaskID, 4, "diff_unavailable"},
		{"unknown task", "missing", 1, "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patch, err := c.Diff(ctx, tc.taskID, tc.turn)
			if tc.code != "" {
				assertCommandError(t, err, http.StatusNotFound, tc.code)
				if patch != "" {
					t.Fatalf("unexpected patch on error: %q", patch)
				}
				return
			}
			if err != nil || !strings.Contains(patch, "diff --git a/addition.txt b/addition.txt") || !strings.Contains(patch, "@@ -0,0 +1 @@\n+checkpoint change\n") {
				t.Fatalf("diff = %q, %v", patch, err)
			}
		})
	}
}

func TestWorkspaceCommandsRewindAndTaskLifecycle(t *testing.T) {
	ctx := commandTestContext(t)
	root := t.TempDir()
	layout := paths.Layout{Root: filepath.Join(root, "state")}
	journal, _, err := store.Open(store.Options{Layout: layout, NoFsync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := journal.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	git := gitws.NewManager(layout.Worktrees(), layout.NoHooks())
	repo := commandRepo(t, ctx, git, root)
	b, err := broker.New(broker.Options{Engine: escalatingCommandEngine{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	session := &commandSession{events: make(chan runtime.Event, 1)}
	adapter := &commandAdapter{session: session}
	m, err := workspace.New(workspace.Options{Store: journal, Git: git, Broker: b, Adapters: map[runtime.Harness]runtime.Adapter{runtime.Codex: adapter}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := m.Close(cleanupCtx); err != nil {
			t.Error(err)
		}
	})
	c := &workspaceCommands{manager: m, broker: b, git: git, journal: journal}
	request := api.CreateTask{RepoID: "ignored-in-favor-of-resolved-path", RepoPath: repo, Harness: "codex", Agent: "agent", Model: "model", Prompt: "first prompt", BaseRef: "HEAD", MaxUSD: 1.25}
	_, err = c.CreateTask(ctx, request)
	assertCommandError(t, err, http.StatusBadRequest, "unknown_repo")
	repoID, err := m.RegisterRepo(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := c.CreateTask(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	spec := adapter.spec
	if spec.TaskID != taskID || spec.Harness != runtime.Codex || spec.Agent != request.Agent || spec.Model != request.Model || spec.MaxUSD != request.MaxUSD || session.prompt != request.Prompt {
		t.Fatalf("creation delivered spec %+v with prompt %q", spec, session.prompt)
	}
	pre := awaitCommandEvent(t, ctx, journal, 0, taskID, event.CheckpointSaved)

	mainFile := filepath.Join(spec.Workdir, "calc", "calc.go")
	deletedFile := filepath.Join(spec.Workdir, "docs", "notes.md")
	addedFile := filepath.Join(spec.Workdir, "addition.txt")
	mainBefore, deletedBefore := readCommandFile(t, mainFile), readCommandFile(t, deletedFile)
	writeCommandFile(t, mainFile, "modified\n")
	writeCommandFile(t, addedFile, "added\n")
	if err := os.Remove(deletedFile); err != nil {
		t.Fatal(err)
	}
	if err := c.Interrupt(ctx, taskID); err != nil || !session.interrupted {
		t.Fatalf("interrupt = %v, delegated = %v", err, session.interrupted)
	}
	// A projected interrupt can precede terminal processing on the live task.
	interrupted := event.MustNew(event.TurnInterrupted, event.TurnInterruptedData{Reason: "test interrupt"}).With(repoID, taskID, session.ID(), 1)
	if !journal.Emit(interrupted) {
		t.Fatal("could not enqueue interrupt")
	}
	awaitCommandEvent(t, ctx, journal, pre.Seq, taskID, event.TurnInterrupted)
	if got := journal.State().Tasks[taskID].Turns[0].Status; got != event.StatusInterrupted {
		t.Fatalf("projected turn = %q, want interrupted", got)
	}
	_, err = c.Rewind(ctx, taskID, 1)
	assertCommandError(t, err, http.StatusConflict, "turn_in_progress")
	_, err = c.SendTurn(ctx, taskID, "overlap")
	assertCommandError(t, err, http.StatusConflict, "turn_in_progress")
	if got := string(readCommandFile(t, mainFile)); got != "modified\n" {
		t.Fatalf("rejected rewind changed the worktree: %q", got)
	}

	session.events <- runtime.Event{Kind: runtime.TurnCompleted, Turn: 1, Status: runtime.StatusInterrupted}
	if _, err := m.WaitTurn(ctx, taskID, 1); err != nil {
		t.Fatal(err)
	}
	completed := awaitCommandEvent(t, ctx, journal, pre.Seq, taskID, event.TurnCompleted)
	_, err = c.Rewind(ctx, taskID, 2)
	assertCommandError(t, err, http.StatusNotFound, "rewind_unavailable")
	data, err := c.Rewind(ctx, taskID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if data.ToRef != gitws.TurnRef(session.ID(), 1, "pre") || !strings.HasPrefix(data.UndoRef, "refs/amase/undo/"+taskID+"/") ||
		!reflect.DeepEqual(data.Restored, []string{"calc/calc.go", "docs/notes.md"}) || !reflect.DeepEqual(data.Removed, []string{"addition.txt"}) {
		t.Fatalf("rewind result = %+v", data)
	}
	if !bytes.Equal(readCommandFile(t, mainFile), mainBefore) || !bytes.Equal(readCommandFile(t, deletedFile), deletedBefore) {
		t.Fatal("rewind did not restore original bytes")
	}
	if _, err := os.Stat(addedFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("added file survived rewind: %v", err)
	}
	if undo, err := git.Git.Run(ctx, repo, nil, "show", data.UndoRef+":addition.txt"); err != nil || undo != "added\n" {
		t.Fatalf("undo contents = %q, %v", undo, err)
	}
	recorded := awaitCommandEvent(t, ctx, journal, completed.Seq, taskID, event.RewindPerformed).Env
	var eventData event.RewindPerformedData
	if err := recorded.Decode(&eventData); err != nil || !reflect.DeepEqual(eventData, data) || recorded.Repo != repoID || recorded.Session != session.ID() || recorded.Turn != 1 {
		t.Fatalf("rewind event = %+v, payload %+v, decode error %v", recorded, eventData, err)
	}
	if turn, err := c.SendTurn(ctx, taskID, "follow-up"); err != nil || turn != 2 || session.prompt != "follow-up" {
		t.Fatalf("send = %d, %v, prompt %q", turn, err, session.prompt)
	}
	if err := m.CloseTask(ctx, taskID, true); err != nil {
		t.Fatal(err)
	}
	_, err = c.Rewind(ctx, taskID, 1)
	assertCommandError(t, err, http.StatusNotFound, "rewind_unavailable")
	assertCommandError(t, c.Interrupt(ctx, taskID), http.StatusConflict, "session_closed")
}

type commandState struct{ state store.State }

func (s commandState) State() store.State       { return s.state }
func (s commandState) Emit(event.Envelope) bool { panic("unexpected event emission") }

type escalatingCommandEngine struct{}

func (escalatingCommandEngine) Evaluate(runtime.ApprovalRequest, policy.Workspace) (runtime.Decision, policy.Action) {
	return runtime.Decision{Verdict: runtime.Escalate}, policy.Action{}
}

type commandAdapter struct {
	session *commandSession
	spec    runtime.SessionSpec
}

func (a *commandAdapter) Harness() runtime.Harness { return runtime.Codex }
func (a *commandAdapter) Start(_ context.Context, spec runtime.SessionSpec, _ runtime.Gate) (runtime.Session, error) {
	a.spec = spec
	return a.session, nil
}

type commandSession struct {
	events      chan runtime.Event
	turn        int
	prompt      string
	interrupted bool
}

func (s *commandSession) ID() string                   { return "command-session" }
func (s *commandSession) ProviderID() string           { return "provider-command-session" }
func (s *commandSession) Events() <-chan runtime.Event { return s.events }
func (s *commandSession) SendTurn(_ context.Context, prompt string) (int, error) {
	s.turn++
	s.prompt = prompt
	return s.turn, nil
}
func (s *commandSession) Interrupt(context.Context) error {
	s.interrupted = true
	return nil
}
func (s *commandSession) Close(context.Context) error {
	close(s.events)
	return nil
}

func commandTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func commandReceive[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case got, ok := <-ch:
		if !ok {
			t.Fatal("channel closed before result")
		}
		return got
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		var zero T
		return zero
	}
}

func awaitCommandEvent(t *testing.T, ctx context.Context, journal *store.Store, after uint64, task string, kind event.Type) store.Committed {
	t.Helper()
	events, stop := journal.Subscribe(after)
	defer stop()
	for {
		got := commandReceive(t, ctx, events)
		if got.Env.Task == task && got.Env.Type == kind {
			return got
		}
	}
}

func assertCommandError(t *testing.T, err error, status int, code string) api.Error {
	t.Helper()
	var got api.Error
	if !errors.As(err, &got) || got.Status != status || got.Code != code {
		t.Fatalf("error = %v (%T), want %d %s", err, err, status, code)
	}
	return got
}

func commandRepo(t *testing.T, ctx context.Context, git *gitws.Manager, root string) string {
	t.Helper()
	repo := filepath.Join(root, "repo")
	if _, err := demo.Create(ctx, repo, git.Git.NoHooks); err != nil {
		t.Fatal(err)
	}
	return repo
}

func readCommandFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeCommandFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}
