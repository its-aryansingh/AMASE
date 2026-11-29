package telemetry

import (
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

type openTool struct {
	key         toolKey
	turn        turnKey
	start       time.Time
	name        string
	fingerprint string
	arguments   string
	result      string
	isError     bool
	decision    *event.PolicyDecidedData
}

func (b *Builder) observeTool(c store.Committed, session sessionKey) []Span {
	turn := turnKey{session, c.Env.Turn}
	switch c.Env.Type {
	case event.ToolRequested:
		var d event.ToolRequestedData
		if c.Env.Decode(&d) != nil || d.CallID == "" {
			return nil
		}
		if tool := b.openTool(turn, d.CallID, c.TS); tool != nil {
			tool.name, tool.fingerprint = d.Tool, d.Fingerprint
			if b.options.Content {
				tool.arguments = string(d.Input)
			}
		}
	case event.PolicyDecided:
		var d event.PolicyDecidedData
		if c.Env.Decode(&d) != nil || d.CallID == "" {
			return nil
		}
		if tool := b.openTool(turn, d.CallID, c.TS); tool != nil {
			// Both approval paths may report the call. Keep evidence of any denial.
			if tool.decision == nil || tool.decision.Verdict != "deny" || d.Verdict == "deny" {
				d.Reason = ""
				tool.decision = &d
			}
		}
	case event.ToolCompleted:
		var d event.ToolCompletedData
		if c.Env.Decode(&d) != nil || d.CallID == "" {
			return nil
		}
		key := toolKey{session, d.CallID}
		tool := b.tools[key]
		if tool == nil {
			return nil
		}
		delete(b.tools, key)
		if tool.turn.number <= 0 {
			tool.turn = turn
		}
		if parent := b.turns[tool.turn]; parent != nil {
			if parent.finishedTools == nil {
				parent.finishedTools = make(map[string]struct{})
			}
			parent.finishedTools[d.CallID] = struct{}{}
		}
		tool.isError = d.IsError
		if b.options.Content {
			tool.result = d.OutputPrefix
		}
		return []Span{tool.finish(c.TS, "")}
	}
	return nil
}

func (b *Builder) openTool(turn turnKey, call string, ts time.Time) *openTool {
	key := toolKey{turn.sessionKey, call}
	if tool := b.tools[key]; tool != nil {
		if ts.Before(tool.start) {
			tool.start = ts
		}
		if tool.turn.number <= 0 && turn.number > 0 {
			tool.turn = turn
		}
		return tool
	}
	if parent := b.turns[turn]; parent != nil {
		if _, finished := parent.finishedTools[call]; finished {
			return nil
		}
	}
	tool := &openTool{key: key, turn: turn, start: ts}
	b.tools[key] = tool
	return tool
}

func (t *openTool) finishTerminal(end time.Time) Span {
	if t.decision != nil && t.decision.Verdict == "deny" {
		return t.finish(end, "")
	}
	return t.finish(end, "unfinished")
}

func (t *openTool) finish(end time.Time, failure string) Span {
	const operation = "execute_tool"
	s := Span{
		TraceID: traceID(t.key.task), SpanID: t.key.spanID(), Name: operation, Kind: SpanInternal,
		Start: t.start, Attributes: []Attribute{stringAttr(attrOperation, operation), stringAttr(attrCallID, t.key.call)},
	}
	if t.turn.number > 0 {
		s.ParentSpanID = t.turn.spanID()
	}
	s.endAt(end)
	if t.name != "" {
		s.Name += " " + t.name
		s.Attributes = append(s.Attributes, stringAttr(attrToolName, t.name))
	}
	fingerprint := t.fingerprint
	if d := t.decision; d != nil {
		s.Attributes = append(s.Attributes,
			stringAttr(attrVerdict, d.Verdict), stringsAttr(attrRules, d.Rules), intAttr(attrDecisionTime, d.DecidedInNs),
		)
		if d.Fingerprint != "" {
			fingerprint = d.Fingerprint
		}
		if failure == "" && d.Verdict == "deny" {
			failure = "denied"
		}
	}
	if fingerprint != "" {
		s.Attributes = append(s.Attributes, stringAttr(attrFingerprint, fingerprint))
	}
	if t.arguments != "" {
		s.Attributes = append(s.Attributes, stringAttr(attrToolArguments, t.arguments))
	}
	if t.result != "" {
		s.Attributes = append(s.Attributes, stringAttr(attrToolResult, t.result))
	}
	if failure == "" && t.isError {
		failure = "tool_error"
	}
	if failure != "" {
		s.Status = Status{Code: StatusError, Message: failure}
	}
	return s
}
