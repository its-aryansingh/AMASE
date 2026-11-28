package telemetry

import (
	"bytes"
	"slices"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

// Builder folds a journal in commit order. Its caller owns it for the lifetime of the subscription.
type Builder struct {
	options     Options
	tasks       map[string]taskInfo
	models      map[sessionKey]string
	turns       map[turnKey]*openTurn
	tools       map[toolKey]*openTool
	beforeStart map[turnKey][]SpanEvent
}

type taskInfo struct{ harness, agent string }

func NewBuilder(o Options) *Builder {
	return &Builder{
		options: o, tasks: make(map[string]taskInfo), models: make(map[sessionKey]string),
		turns: make(map[turnKey]*openTurn), tools: make(map[toolKey]*openTool),
		beforeStart: make(map[turnKey][]SpanEvent),
	}
}

// Observe returns spans whose terminal event has been committed.
func (b *Builder) Observe(c store.Committed) []Span {
	e := c.Env
	if e.Type == event.TaskCreated {
		var d event.TaskCreatedData
		if e.Decode(&d) == nil {
			task := d.TaskID
			if task == "" {
				task = e.Task
			}
			if task != "" {
				b.tasks[task] = taskInfo{d.Harness, d.Agent}
			}
		}
		return nil
	}
	if e.Type == event.WorktreeRemoved {
		delete(b.tasks, e.Task)
		return nil
	}
	if e.Task == "" || e.Session == "" {
		return nil
	}
	session := sessionKey{e.Task, e.Session}
	switch e.Type {
	case event.SessionStarted:
		var d event.SessionStartedData
		if e.Decode(&d) == nil {
			b.models[session] = d.Model
		}
		return nil
	case event.SessionEnded:
		delete(b.models, session)
		for key := range b.beforeStart {
			if key.sessionKey == session {
				delete(b.beforeStart, key)
			}
		}
		return nil
	case event.ToolRequested, event.PolicyDecided, event.ToolCompleted:
		return b.observeTool(c, session)
	}
	if e.Turn <= 0 {
		return nil
	}
	return b.observeTurn(c, turnKey{session, e.Turn})
}

// Flush emits unfinished spans and clears open state. The sort makes replay independent of map iteration.
func (b *Builder) Flush(now time.Time) []Span {
	spans := make([]Span, 0, len(b.turns)+len(b.tools))
	for _, tool := range b.tools {
		spans = append(spans, tool.finish(now, "unfinished"))
	}
	for _, turn := range b.turns {
		if !turn.hookEnd.IsZero() {
			spans = append(spans, turn.finish(turn.hookEnd, turn.hookResult, "unfinished"))
		} else {
			spans = append(spans, turn.finish(now, event.TurnCompletedData{}, "unfinished"))
		}
	}
	clear(b.tools)
	clear(b.turns)
	clear(b.beforeStart)
	slices.SortFunc(spans, func(a, b Span) int {
		if order := a.Start.Compare(b.Start); order != 0 {
			return order
		}
		return bytes.Compare(a.SpanID[:], b.SpanID[:])
	})
	return spans
}
