package telemetry

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

var fixtureTime = time.Unix(1700000000, 123).UTC()

const (
	taskPrompt = "sensitive task prompt"
	turnPrompt = "sensitive turn prompt"
	modelText  = "sensitive model text"
	toolInput  = "sensitive tool input"
	toolOutput = "sensitive tool output"
	policyText = "sensitive policy explanation"
)

type journal []store.Committed

func (j *journal) add(turn int, typ event.Type, data any) store.Committed {
	c := committed(len(*j)+1, "task1", "session1", turn, typ, data)
	*j = append(*j, c)
	return c
}

func committed(seq int, task, session string, turn int, typ event.Type, data any) store.Committed {
	return store.Committed{
		Seq: uint64(seq), TS: fixtureTime.Add(time.Duration(seq) * time.Millisecond),
		Env: event.MustNew(typ, data).With("repo1", task, session, turn),
	}
}

func traceFixture() journal {
	var j journal
	j.add(0, event.TaskCreated, event.TaskCreatedData{TaskID: "task1", Harness: "claude", Prompt: taskPrompt})
	j.add(0, event.SessionStarted, event.SessionStartedData{Model: "fixture-model"})
	j.add(1, event.PinInjected, event.PinInjectedData{BundleSHA256: "fixture-bundle-digest", TokensEst: 3})
	j.add(1, event.TurnStarted, event.TurnStartedData{Prompt: turnPrompt})
	j.add(1, event.CheckpointSaved, event.CheckpointSavedData{Phase: "pre", Ref: "refs/amase/pre", Commit: "fixture-commit", Tree: "fixture-tree"})
	j.add(1, event.PolicyDecided, event.PolicyDecidedData{CallID: "call1", Verdict: "deny", Rules: []string{"rule1", "rule2"}, DecidedInNs: 41, Fingerprint: "fixture-policy-digest", Reason: policyText})
	j.add(1, event.ToolRequested, event.ToolRequestedData{CallID: "call1", Tool: "Bash", Input: json.RawMessage(`{"command":"sensitive tool input"}`), Fingerprint: "fixture-request-digest"})
	j.add(1, event.ToolCompleted, event.ToolCompletedData{CallID: "call1", OutputPrefix: toolOutput})
	j.add(1, event.AssistantText, event.AssistantTextData{Text: modelText})
	j.add(1, event.UsageReported, event.UsageReportedData{MessageID: "message1", Input: 12, Output: 7, CacheRead: 4, CacheWrite: 2})
	j.add(1, event.UsageReported, event.UsageReportedData{MessageID: "message1", Input: 100, Output: 100, CacheRead: 100, CacheWrite: 100})
	j.add(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK, StopReason: "stop_hook"})
	j.add(1, event.GovernorSignal, event.GovernorSignalData{Kind: "loop", Mode: "shadow", Steps: 3, Tokens: 54})
	j.add(1, event.AttritionDetected, event.AttritionDetectedData{CallID: "call1", Kind: "truncated"})
	j.add(1, event.UsageReported, event.UsageReportedData{MessageID: "message2", Input: 8, Output: 3, CacheRead: 2, CacheWrite: 1})
	j.add(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK, StopReason: "end_turn", CostUSD: 0.0025})
	return j
}

func build(b *Builder, j journal) []Span {
	var spans []Span
	for _, record := range j {
		spans = append(spans, b.Observe(record)...)
	}
	return spans
}

func expectSpan(t *testing.T, spans []Span) Span {
	t.Helper()
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1", len(spans))
	}
	return spans[0]
}

func testAttrs(attrs []Attribute) map[string]Value {
	m := make(map[string]Value, len(attrs))
	for _, a := range attrs {
		m[a.Key] = a.Value
	}
	return m
}
