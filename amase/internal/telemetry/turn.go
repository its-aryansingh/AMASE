package telemetry

import (
	"strings"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

type openTurn struct {
	span          Span
	usage         event.UsageReportedData
	seenUsage     map[string]struct{}
	finishedTools map[string]struct{}
	text          strings.Builder
	hookEnd       time.Time
	hookResult    event.TurnCompletedData
}

func (b *Builder) observeTurn(c store.Committed, key turnKey) []Span {
	turn := b.turns[key]
	if turn == nil {
		switch c.Env.Type {
		case event.TurnStarted:
			b.startTurn(c, key)
		case event.PinInjected:
			// C10 can journal the pin immediately before TurnStarted.
			if ev, ok := turnEvent(c); ok {
				b.beforeStart[key] = append(b.beforeStart[key], ev)
			}
		}
		return nil
	}
	switch c.Env.Type {
	case event.AssistantText:
		if b.options.Content {
			turn.appendText(c.Env)
		}
	case event.UsageReported:
		turn.addUsage(c.Env)
	case event.TurnCompleted:
		var d event.TurnCompletedData
		if c.Env.Decode(&d) != nil {
			return nil
		}
		// Older hook records and the current Stop hook use different sentinels.
		if d.StopReason == "hook" || d.StopReason == "stop_hook" {
			turn.hookEnd, turn.hookResult = c.TS, d
			return nil
		}
		delete(b.turns, key)
		return []Span{turn.finish(c.TS, d, "")}
	case event.TurnInterrupted:
		delete(b.turns, key)
		d := event.TurnCompletedData{Status: event.StatusInterrupted, StopReason: event.StatusInterrupted}
		return []Span{turn.finish(c.TS, d, "")}
	default:
		if ev, ok := turnEvent(c); ok {
			turn.span.Events = append(turn.span.Events, ev)
		}
	}
	return nil
}

func (b *Builder) startTurn(c store.Committed, key turnKey) {
	info := b.tasks[key.task]
	harness := info.harness
	if harness == "" {
		harness = "unknown"
	}
	agent := harness
	if harness == "acp" && info.agent != "" {
		agent += " " + info.agent
	}
	const operation = "invoke_agent"
	span := Span{
		TraceID: traceID(key.task), SpanID: key.spanID(), Name: operation + " " + harness,
		Kind: SpanInternal, Start: c.TS, Events: b.beforeStart[key],
		Attributes: []Attribute{
			stringAttr(attrOperation, operation), stringAttr(attrAgent, agent),
			stringAttr(attrTaskID, key.task), intAttr(attrTurn, int64(key.number)),
		},
	}
	delete(b.beforeStart, key)
	if model := b.models[key.sessionKey]; model != "" {
		span.Attributes = append(span.Attributes, stringAttr(attrModel, model))
	}
	if b.options.Content {
		var d event.TurnStartedData
		if c.Env.Decode(&d) == nil && d.Prompt != "" {
			span.Attributes = append(span.Attributes, stringAttr(attrPrompt, d.Prompt))
		}
	}
	b.turns[key] = &openTurn{span: span}
}

func (t *openTurn) addUsage(e event.Envelope) {
	var d event.UsageReportedData
	if e.Decode(&d) != nil {
		return
	}
	if d.MessageID != "" {
		if _, seen := t.seenUsage[d.MessageID]; seen {
			return
		}
		if t.seenUsage == nil {
			t.seenUsage = make(map[string]struct{})
		}
		t.seenUsage[d.MessageID] = struct{}{}
	}
	t.usage.Input += d.Input
	t.usage.Output += d.Output
	t.usage.CacheRead += d.CacheRead
	t.usage.CacheWrite += d.CacheWrite
}

func (t *openTurn) appendText(e event.Envelope) {
	// Bound opt-in text capture to one journal payload plus the truncation marker.
	remaining := event.MaxDataBytes - t.text.Len()
	if remaining <= 0 {
		return
	}
	var d event.AssistantTextData
	if e.Decode(&d) == nil {
		t.text.WriteString(event.Clip(d.Text, remaining))
	}
}

func (t *openTurn) finish(end time.Time, d event.TurnCompletedData, failure string) Span {
	s := t.span
	s.endAt(end)
	s.Attributes = append(s.Attributes,
		intAttr(attrInputTokens, t.usage.Input), intAttr(attrOutputTokens, t.usage.Output),
		intAttr(attrCacheReadTokens, t.usage.CacheRead), intAttr(attrCacheWriteTokens, t.usage.CacheWrite),
		doubleAttr(attrCost, d.CostUSD),
	)
	if d.StopReason != "" {
		s.Attributes = append(s.Attributes, stringAttr(attrStopReason, d.StopReason))
	}
	if t.text.Len() > 0 {
		s.Attributes = append(s.Attributes, stringAttr(attrAssistantText, t.text.String()))
	}
	if failure == "" && (d.Status == event.StatusError || d.Status == event.StatusInterrupted) {
		failure = d.Status
	}
	if failure != "" {
		s.Status = Status{Code: StatusError, Message: failure}
	}
	return s
}
