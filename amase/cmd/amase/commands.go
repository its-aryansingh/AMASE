package main

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"strings"
	"sync"

	"github.com/its-aryansingh/amase/internal/api"
	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
	"github.com/its-aryansingh/amase/internal/workspace"
)

type commandJournal interface {
	State() store.State
	Emit(event.Envelope) bool
}

type workspaceCommands struct {
	manager   *workspace.Manager
	broker    *broker.Broker
	git       *gitws.Manager
	journal   commandJournal
	harnesses []api.Harness

	approvalMu        sync.Mutex
	resolvedApprovals map[string]struct{}
}

var _ api.Commands = (*workspaceCommands)(nil)

func (c *workspaceCommands) CreateTask(ctx context.Context, r api.CreateTask) (string, error) {
	return c.createTask(ctx, r, "", nil)
}

func (c *workspaceCommands) createTask(ctx context.Context, r api.CreateTask, group string, issue *event.IssueRef) (string, error) {
	if strings.HasPrefix(r.BaseRef, "-") {
		return "", api.Error{Status: http.StatusBadRequest, Code: "invalid_request", Message: "base ref cannot begin with a dash"}
	}
	if !c.hasHarness(r.Harness, r.Agent) {
		return "", api.Error{Status: http.StatusBadRequest, Code: "harness_unavailable", Message: "agent is unavailable"}
	}
	info, err := c.manager.CreateTask(ctx, workspace.TaskSpec{
		Repo: r.RepoPath, Harness: runtime.Harness(r.Harness), Agent: r.Agent,
		Model: r.Model, Prompt: r.Prompt, BaseRef: r.BaseRef, MaxUSD: r.MaxUSD,
		Group: group, Issue: issue,
	})
	return info.ID, commandError(err)
}

func (c *workspaceCommands) SendTurn(ctx context.Context, taskID, prompt string) (int, error) {
	turn, err := c.manager.SendTurn(ctx, taskID, prompt)
	return turn, commandError(err)
}

func (c *workspaceCommands) Interrupt(ctx context.Context, taskID string) error {
	return commandError(c.manager.Interrupt(ctx, taskID))
}

func (c *workspaceCommands) Decide(_ context.Context, id, decision, reason string) error {
	// Resolve removes the approval before its terminal event reaches the journal.
	// Serialize decisions and remember successful IDs so immediate retries get 409.
	c.approvalMu.Lock()
	defer c.approvalMu.Unlock()
	err := c.broker.Resolve(id, decision == "allow", reason, "human")
	if err == nil {
		if c.resolvedApprovals == nil {
			c.resolvedApprovals = make(map[string]struct{})
		}
		c.resolvedApprovals[id] = struct{}{}
		return nil
	}
	if !errors.Is(err, broker.ErrUnknownApproval) {
		return commandError(err)
	}
	if _, ok := c.resolvedApprovals[id]; ok {
		return alreadyResolved()
	}
	if a := c.journal.State().Approvals[id]; a != nil {
		switch a.State {
		case event.StateApproved, event.StateDenied, event.StateTimedOut:
			return alreadyResolved()
		}
	}
	return api.Error{Status: http.StatusNotFound, Code: "not_found", Message: "approval not found"}
}

func alreadyResolved() api.Error {
	return api.Error{Status: http.StatusConflict, Code: "already_resolved", Message: "approval already resolved"}
}

func (c *workspaceCommands) Diff(ctx context.Context, taskID string, turn int) (string, error) {
	s := c.journal.State()
	task := s.Tasks[taskID]
	if task == nil {
		return "", commandError(workspace.ErrUnknownTask)
	}
	session := checkpointSession(task, turn)
	// Checkpoint refs are shared with the original repository and survive the
	// removal of the task's worktree.
	repo := s.Repos[task.RepoID]
	if session == "" || repo == "" {
		return "", diffUnavailable
	}
	post, err := c.checkpointObject(ctx, repo, gitws.TurnRef(session, turn, "post"), "commit", diffUnavailable)
	if err != nil {
		return "", err
	}
	pre, err := c.checkpointObject(ctx, repo, gitws.TurnRef(session, turn, "pre"), "commit", diffUnavailable)
	if err != nil {
		return "", err
	}
	patch, err := c.git.Diff(ctx, gitws.Worktree{Path: repo}, gitws.Checkpoint{Commit: pre}, gitws.Checkpoint{Commit: post})
	if err != nil {
		return "", commandError(err)
	}
	return patch, nil
}

func (c *workspaceCommands) Rewind(ctx context.Context, taskID string, toTurn int) (event.RewindPerformedData, error) {
	wt, release, err := c.manager.LockIdleWorktree(ctx, taskID)
	if err != nil {
		return event.RewindPerformedData{}, commandError(err)
	}
	defer release()

	task := c.journal.State().Tasks[taskID]
	session := checkpointSession(task, toTurn)
	if session == "" {
		return event.RewindPerformedData{}, rewindUnavailable
	}
	ref := gitws.TurnRef(session, toTurn, "pre")
	tree, err := c.checkpointObject(ctx, wt.Path, ref, "tree", rewindUnavailable)
	if err != nil {
		return event.RewindPerformedData{}, err
	}
	if err := ctx.Err(); err != nil {
		return event.RewindPerformedData{}, commandError(err)
	}
	// Once restoration starts, let Git finish even if the client disconnects.
	result, err := c.git.Rewind(context.WithoutCancel(ctx), wt, gitws.Checkpoint{Ref: ref, Tree: tree})
	if err != nil {
		return event.RewindPerformedData{}, commandError(err)
	}
	data := event.RewindPerformedData{ToRef: ref, UndoRef: result.Undo.Ref, Restored: result.Restored, Removed: result.Removed}
	env, err := event.New(event.RewindPerformed, data)
	if err != nil {
		// Large changes can exceed the journal's payload limit. Keep both refs in
		// the audit trail and return the complete path lists to the caller.
		env, err = event.New(event.RewindPerformed, event.RewindPerformedData{ToRef: data.ToRef, UndoRef: data.UndoRef})
	}
	if err != nil || !c.journal.Emit(env.With(task.RepoID, taskID, session, toTurn)) {
		return data, internalCommandError
	}
	return data, nil
}

func checkpointSession(task *store.Task, turn int) string {
	if task != nil {
		for _, tr := range task.Turns {
			if tr.N == turn {
				if tr.Session != "" {
					return tr.Session
				}
				return task.Session
			}
		}
	}
	return ""
}

func (c *workspaceCommands) checkpointObject(ctx context.Context, dir, ref, kind string, unavailable api.Error) (string, error) {
	object, err := c.git.Git.Run(ctx, dir, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{"+kind+"}")
	if err == nil {
		return strings.TrimSpace(object), nil
	}
	if ctx.Err() != nil {
		return "", commandError(ctx.Err())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return "", unavailable
	}
	return "", commandError(err)
}

var (
	diffUnavailable      = api.Error{Status: http.StatusNotFound, Code: "diff_unavailable", Message: "turn diff unavailable"}
	rewindUnavailable    = api.Error{Status: http.StatusNotFound, Code: "rewind_unavailable", Message: "rewind checkpoint or worktree unavailable"}
	internalCommandError = api.Error{Status: http.StatusInternalServerError, Code: "internal", Message: "internal error"}
)

func commandError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, workspace.ErrUnknownTask):
		return api.Error{Status: http.StatusNotFound, Code: "not_found", Message: "task not found"}
	case errors.Is(err, workspace.ErrRepoNotRegistered):
		return api.Error{Status: http.StatusBadRequest, Code: "unknown_repo", Message: "repository is not registered"}
	case errors.Is(err, workspace.ErrTurnInProgress):
		return api.Error{Status: http.StatusConflict, Code: "turn_in_progress", Message: "a turn is already running"}
	case errors.Is(err, workspace.ErrSessionClosed):
		return api.Error{Status: http.StatusConflict, Code: "session_closed", Message: "task session is closed"}
	case errors.Is(err, workspace.ErrManagerClosed):
		return api.Error{Status: http.StatusServiceUnavailable, Code: "not_ready", Message: "workspace is shutting down"}
	case errors.Is(err, workspace.ErrWorktreeRemoved):
		return rewindUnavailable
	case errors.Is(err, context.Canceled):
		return api.Error{Status: http.StatusRequestTimeout, Code: "request_canceled", Message: "request canceled"}
	case errors.Is(err, context.DeadlineExceeded):
		return api.Error{Status: http.StatusGatewayTimeout, Code: "deadline_exceeded", Message: "operation timed out"}
	default:
		return internalCommandError
	}
}
