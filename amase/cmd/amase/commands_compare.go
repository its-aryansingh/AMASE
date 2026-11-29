package main

import (
	"context"
	"errors"
	"sync"

	"github.com/its-aryansingh/amase/internal/api"
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/runtime"
)

func (c *workspaceCommands) hasHarness(harness, agent string) bool {
	if c.harnesses == nil {
		return availableAdapters()[runtime.Harness(harness)] != nil
	}
	for _, entry := range c.harnesses {
		if entry.ID == harness && (entry.Agent == agent || agent == "") && entry.Available {
			return true
		}
	}
	return false
}

func (c *workspaceCommands) Compare(ctx context.Context, r api.CompareTask) (api.CompareResult, error) {
	result := api.CompareResult{Group: event.NewID("grp"), Tasks: make([]api.CompareTaskResult, len(r.Harnesses))}
	var starters sync.WaitGroup
	for i, entry := range r.Harnesses {
		starters.Add(1)
		go func() {
			defer starters.Done()
			task := api.CompareTaskResult{Harness: entry.Harness, Agent: entry.Agent}
			id, err := c.createTask(ctx, api.CreateTask{
				RepoID: r.RepoID, RepoPath: r.RepoPath, Prompt: r.Prompt, BaseRef: r.BaseRef, MaxUSD: r.MaxUSD,
				Harness: entry.Harness, Agent: entry.Agent, Model: entry.Model,
			}, result.Group, r.Issue)
			if err == nil {
				task.TaskID = id
			} else {
				failure := internalCommandError
				_ = errors.As(err, &failure)
				task.Error = &api.CompareTaskError{Code: failure.Code, Message: failure.Message}
			}
			result.Tasks[i] = task
		}()
	}
	starters.Wait()
	return result, nil
}
