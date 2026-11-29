package telemetry

import (
	"strings"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

const maxTurnGraceMultiplier = 4

type openTurn struct {
	span          Span
	harness       string
	sessionModel  string
	usage         event.UsageReportedData
	inputTokens   int64
	seenUsage     map[string]struct{}
	finishedTools map[string]struct{}
	text          strings.Builder
	hookEnd       time.Time
	hookResult    event.TurnCompletedData

	completed  bool
	endTS      time.Time
	endData    event.TurnCompletedData
	endFailure string
	readyAt    time.Time
	maxReadyAt time.Time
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
		if turn.completed {
			turn.bumpGrace(b.currentTime(), b.turnGrace)
		}
	case event.UsageReported:
		turn.addUsage(c.Env)
		if turn.completed {
			turn.bumpGrace(b.currentTime(), b.turnGrace)
		}
	case event.TurnCompleted:
		if turn.completed {
			return nil
		}
		var d event.TurnCompletedData
		if c.Env.Decode(&d) != nil {
			return nil
		}
		// Older hook records and the current Stop hook use different sentinels.
		if d.StopReason == "hook" || d.StopReason == "stop_hook" {
			turn.hookEnd, turn.hookResult = c.TS, d
			return nil
		}
		return b.completeTurn(key, turn, c.TS, d)
	case event.TurnInterrupted:
		if turn.completed {
			return nil
		}
		d := event.TurnCompletedData{Status: event.StatusInterrupted, StopReason: event.StatusInterrupted}
		return b.completeTurn(key, turn, c.TS, d)
	default:
		if ev, ok := turnEvent(c); ok {
			if !turn.completed || c.Env.Type == event.AttritionDetected {
				turn.span.Events = append(turn.span.Events, ev)
				if turn.completed {
					turn.bumpGrace(b.currentTime(), b.turnGrace)
				}
			}
		}
	}
	return nil
}

func (b *Builder) completeTurn(key turnKey, turn *openTurn, end time.Time, d event.TurnCompletedData) []Span {
	spans := b.flushTurnTools(key, end, turn)
	if b.turnGrace <= 0 {
		delete(b.turns, key)
		spans = append(spans, turn.finish(end, d, ""))
		sortSpans(spans)
		return spans
	}
	turn.markCompleted(end, d, "", b.currentTime(), b.turnGrace)
	sortSpans(spans)
	return spans
}

func (t *openTurn) markCompleted(end time.Time, d event.TurnCompletedData, failure string, now time.Time, grace time.Duration) {
	t.completed = true
	t.endTS = end
	t.endData = d
	t.endFailure = failure
	t.readyAt = now.Add(grace)
	t.maxReadyAt = now.Add(grace * maxTurnGraceMultiplier)
}

func (t *openTurn) bumpGrace(now time.Time, grace time.Duration) {
	if !t.completed || grace <= 0 {
		return
	}
	next := now.Add(grace)
	if next.After(t.maxReadyAt) {
		next = t.maxReadyAt
	}
	if next.After(t.readyAt) {
		t.readyAt = next
	}
}

func (b *Builder) startTurn(c store.Committed, key turnKey) {
	info := b.tasks[key.task]
	rawHarness := info.harness
	harness := rawHarness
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
	model := b.models[key.sessionKey]
	if model != "" {
		span.Attributes = append(span.Attributes, stringAttr(attrModel, model))
	}
	if b.options.Content {
		var d event.TurnStartedData
		if c.Env.Decode(&d) == nil && d.Prompt != "" {
			span.Attributes = append(span.Attributes, stringAttr(attrPrompt, d.Prompt))
		}
	}
	b.turns[key] = &openTurn{span: span, harness: rawHarness, sessionModel: model}
}

func isClaudeProvider(harness, sessionModel, usageModel string) bool {
	if harness != "" {
		return strings.EqualFold(harness, "claude")
	}
	model := strings.ToLower(usageModel)
	if model == "" {
		model = strings.ToLower(sessionModel)
	}
	return strings.HasPrefix(model, "claude")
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
	input := d.Input
	switch {
	case strings.EqualFold(t.harness, "codex"):
		// The Codex adapter subtracts cache reads from its provider's input total.
		input += d.CacheRead
	case isClaudeProvider(t.harness, t.sessionModel, d.Model):
		// Claude reports uncached input and both cache counts separately.
		input += d.CacheRead + d.CacheWrite
	}
	t.inputTokens += input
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
		intAttr(attrInputTokens, t.inputTokens), intAttr(attrOutputTokens, t.usage.Output),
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
