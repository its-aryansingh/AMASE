package main

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/api"
	"github.com/its-aryansingh/amase/internal/broker"
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
	"github.com/its-aryansingh/amase/internal/workspace"
)

func TestWorkspaceCommandsComparePreservesAgentOutcomesAndJournalMetadata(t *testing.T) {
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
	adapter := &commandAdapter{session: &commandSession{events: make(chan runtime.Event, 1)}}
	m, err := workspace.New(workspace.Options{Store: journal, Git: git, Broker: b,
		Adapters: map[runtime.Harness]runtime.Adapter{runtime.Codex: adapter}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := m.Close(cleanup); err != nil {
			t.Error(err)
		}
	})
	repoID, err := m.RegisterRepo(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}

	commands := &workspaceCommands{manager: m, journal: journal,
		harnesses: []api.Harness{{ID: "codex", Available: true}, {ID: "acp", Agent: "gemini"}}}
	ref := event.IssueRef{URL: "https://github.com/owner/repo/issues/42", Repo: "owner/repo", Number: 42, Title: "Fix Sum"}
	req := api.CompareTask{RepoID: repoID, RepoPath: repo, Prompt: "fix", BaseRef: "HEAD", MaxUSD: 0.75, Issue: &ref,
		Harnesses: []api.CompareHarness{{Harness: "acp", Agent: "gemini"}, {Harness: "codex", Model: "small"}}}
	result, err := commands.Compare(ctx, req)
	if err != nil || len(result.Tasks) != 2 || !strings.HasPrefix(result.Group, "grp_") ||
		result.Tasks[0].TaskID != "" || result.Tasks[0].Error == nil || result.Tasks[0].Error.Code != "harness_unavailable" ||
		result.Tasks[1].TaskID == "" || result.Tasks[1].Error != nil {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	id := result.Tasks[1].TaskID
	awaitCommandEvent(t, ctx, journal, 0, id, event.TaskCreated)
	task := journal.State().Tasks[id]
	if task.Group != result.Group || task.Issue == nil || *task.Issue != ref || task.RepoID != repoID ||
		adapter.spec.MaxUSD != req.MaxUSD || adapter.spec.Model != "small" || adapter.session.prompt != req.Prompt {
		t.Fatalf("task=%+v spec=%+v", task, adapter.spec)
	}
	_, err = commands.CreateTask(ctx, api.CreateTask{RepoPath: repo, Harness: "acp", Agent: "gemini", Prompt: "fix"})
	assertCommandError(t, err, http.StatusBadRequest, "harness_unavailable")
}
