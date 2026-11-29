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
	turnGrace   time.Duration
	now         func() time.Time
}

type taskInfo struct{ harness, agent string }

func NewBuilder(o Options) *Builder {
	return &Builder{
		options: o, tasks: make(map[string]taskInfo), models: make(map[sessionKey]string),
		turns: make(map[turnKey]*openTurn), tools: make(map[toolKey]*openTool),
		beforeStart: make(map[turnKey][]SpanEvent),
		now:         time.Now,
	}
}

func (b *Builder) currentTime() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (b *Builder) setTurnGrace(d time.Duration) {
	b.turnGrace = d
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
	if e.Type == event.DaemonStopped {
		return b.sealCompleted()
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
		return b.endSession(session, c.TS)
	case event.ToolRequested, event.PolicyDecided, event.ToolCompleted:
		return b.observeTool(c, session)
	}
	if e.Turn <= 0 {
		return nil
	}
	return b.observeTurn(c, turnKey{session, e.Turn})
}

func (b *Builder) flushTurnTools(key turnKey, end time.Time, parent *openTurn) []Span {
	var spans []Span
	for k, tool := range b.tools {
		if tool.turn != key {
			continue
		}
		delete(b.tools, k)
		if parent != nil {
			if parent.finishedTools == nil {
				parent.finishedTools = make(map[string]struct{})
			}
			parent.finishedTools[k.call] = struct{}{}
		}
		spans = append(spans, tool.finishTerminal(end))
	}
	return spans
}

func (b *Builder) endSession(session sessionKey, end time.Time) []Span {
	var spans []Span
	for k, tool := range b.tools {
		if k.sessionKey != session {
			continue
		}
		delete(b.tools, k)
		if parent := b.turns[tool.turn]; parent != nil {
			if parent.finishedTools == nil {
				parent.finishedTools = make(map[string]struct{})
			}
			parent.finishedTools[k.call] = struct{}{}
		}
		spans = append(spans, tool.finishTerminal(end))
	}
	for key, turn := range b.turns {
		if key.sessionKey != session || turn.completed {
			continue
		}
		endTS := end
		var data event.TurnCompletedData
		if !turn.hookEnd.IsZero() {
			endTS, data = turn.hookEnd, turn.hookResult
		}
		if b.turnGrace <= 0 {
			delete(b.turns, key)
			spans = append(spans, turn.finish(endTS, data, "unfinished"))
		} else {
			turn.markCompleted(endTS, data, "unfinished", b.currentTime(), b.turnGrace)
		}
	}
	sortSpans(spans)
	return spans
}

func (b *Builder) sealReady(now time.Time) []Span {
	var spans []Span
	for key, turn := range b.turns {
		if turn.completed && !now.Before(turn.readyAt) {
			delete(b.turns, key)
			spans = append(spans, turn.finish(turn.endTS, turn.endData, turn.endFailure))
		}
	}
	sortSpans(spans)
	return spans
}

func (b *Builder) sealCompleted() []Span {
	var spans []Span
	for key, turn := range b.turns {
		if turn.completed {
			delete(b.turns, key)
			spans = append(spans, turn.finish(turn.endTS, turn.endData, turn.endFailure))
		}
	}
	sortSpans(spans)
	return spans
}

func (b *Builder) nextSealTime() time.Time {
	var earliest time.Time
	for _, turn := range b.turns {
		if !turn.completed {
			continue
		}
		if earliest.IsZero() || turn.readyAt.Before(earliest) {
			earliest = turn.readyAt
		}
	}
	return earliest
}

// Flush emits unfinished spans and clears open state. The sort makes replay independent of map iteration.
func (b *Builder) Flush(now time.Time) []Span {
	spans := make([]Span, 0, len(b.turns)+len(b.tools))
	for _, tool := range b.tools {
		spans = append(spans, tool.finish(now, "unfinished"))
	}
	for _, turn := range b.turns {
		switch {
		case turn.completed:
			spans = append(spans, turn.finish(turn.endTS, turn.endData, turn.endFailure))
		case !turn.hookEnd.IsZero():
			spans = append(spans, turn.finish(turn.hookEnd, turn.hookResult, "unfinished"))
		default:
			spans = append(spans, turn.finish(now, event.TurnCompletedData{}, "unfinished"))
		}
	}
	clear(b.tools)
	clear(b.turns)
	clear(b.beforeStart)
	sortSpans(spans)
	return spans
}

func sortSpans(spans []Span) {
	slices.SortFunc(spans, func(a, b Span) int {
		if order := a.Start.Compare(b.Start); order != 0 {
			return order
		}
		return bytes.Compare(a.SpanID[:], b.SpanID[:])
	})
}
