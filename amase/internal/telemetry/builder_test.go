package telemetry

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
)

func TestTurnBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, hook, result, status string
		interrupt                  bool
	}{
		{name: "contract hook and success", hook: "hook", result: "end_turn"},
		{name: "Claude Stop hook and error", hook: "stop_hook", result: "runtime_error", status: event.StatusError},
		{name: "interrupted completion", hook: "stop_hook", result: "interrupted", status: event.StatusInterrupted},
		{name: "recovery interruption", hook: "stop_hook", result: "interrupted", status: event.StatusInterrupted, interrupt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBuilder(Options{})
			var j journal
			start := j.add(1, event.TurnStarted, event.TurnStartedData{})
			j.add(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK, StopReason: tc.hook})
			if spans := build(b, j); len(spans) != 0 {
				t.Fatalf("hook completed %d spans", len(spans))
			}
			end := committed(3, "task1", "session1", 1, event.TurnCompleted, event.TurnCompletedData{Status: tc.status, StopReason: tc.result})
			if tc.interrupt {
				end.Env = event.MustNew(event.TurnInterrupted, event.TurnInterruptedData{Reason: policyText}).With("repo1", "task1", "session1", 1)
			}
			s := expectSpan(t, b.Observe(end))
			if s.Start != start.TS || s.End != end.TS {
				t.Fatalf("span bounds = %v and %v", s.Start, s.End)
			}
			want := Status{}
			if tc.status != "" {
				want = Status{Code: StatusError, Message: tc.status}
			}
			stop := testAttrs(s.Attributes)[attrStopReason].String
			if s.Status != want || stop == nil || *stop != tc.result {
				t.Fatalf("status = %+v, stop reason = %v", s.Status, stop)
			}
			if len(b.Observe(end)) != 0 || len(b.Flush(end.TS)) != 0 {
				t.Fatal("duplicate completion emitted another span")
			}
		})
	}
}

func TestUsageDedupe(t *testing.T) {
	b := NewBuilder(Options{})
	var j journal
	for turn := 1; turn <= 2; turn++ {
		j.add(turn, event.TurnStarted, event.TurnStartedData{})
		for _, messageID := range []string{"shared-message", "shared-message", "", ""} {
			j.add(turn, event.UsageReported, event.UsageReportedData{MessageID: messageID, Input: 3, Output: 1, CacheRead: 9, CacheWrite: 4})
		}
		j.add(turn, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK})
	}
	spans := build(b, j)
	if len(spans) != 2 {
		t.Fatalf("got %d spans, want 2", len(spans))
	}
	for _, s := range spans {
		attrs := testAttrs(s.Attributes)
		for k, want := range map[string]int64{attrInputTokens: 9, attrOutputTokens: 3, attrCacheReadTokens: 27, attrCacheWriteTokens: 12} {
			if n := attrs[k].Int; n == nil || *n != want {
				t.Errorf("%s = %v, want %d", k, n, want)
			}
		}
	}
}

func TestSessionMetadataIsolation(t *testing.T) {
	b := NewBuilder(Options{})
	const task = "acp-task"
	b.Observe(committed(1, task, "", 0, event.TaskCreated, event.TaskCreatedData{Harness: "acp", Agent: "agent1"}))
	for i, session := range []string{"first", "second"} {
		model := "model-" + session
		b.Observe(committed(2+i, task, session, 0, event.SessionStarted, event.SessionStartedData{Model: model}))
		b.Observe(committed(4+i, task, session, 1, event.TurnStarted, event.TurnStartedData{}))
	}
	var ids []SpanID
	for i, session := range []string{"first", "second"} {
		s := expectSpan(t, b.Observe(committed(6+i, task, session, 1, event.TurnCompleted, event.TurnCompletedData{})))
		ids = append(ids, s.SpanID)
		attrs := testAttrs(s.Attributes)
		agent, model := attrs[attrAgent].String, attrs[attrModel].String
		if s.Name != "invoke_agent acp" || agent == nil || *agent != "acp agent1" || model == nil || *model != "model-"+session {
			t.Fatalf("unexpected span metadata for %s: %+v", session, s)
		}
	}
	if ids[0] == ids[1] {
		t.Fatal("sessions reused a turn span ID")
	}
}

func TestToolLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name, verdict, failure string
		policyFirst, isError   bool
	}{
		{name: "request first", verdict: "allow"},
		{name: "policy first", verdict: "allow", policyFirst: true},
		{name: "denied", verdict: "deny", failure: "denied"},
		{name: "execution error", verdict: "allow", isError: true, failure: "tool_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBuilder(Options{})
			var j journal
			j.add(1, event.TurnStarted, event.TurnStartedData{})
			req := event.ToolRequestedData{CallID: "1", Tool: "fixture-tool", Fingerprint: "request-digest"}
			policy := event.PolicyDecidedData{CallID: "1", Verdict: tc.verdict}
			if tc.policyFirst {
				j.add(1, event.PolicyDecided, policy)
				j.add(1, event.ToolRequested, req)
			} else {
				j.add(1, event.ToolRequested, req)
				j.add(1, event.PolicyDecided, policy)
			}
			if tc.verdict == "deny" {
				j.add(1, event.PolicyDecided, event.PolicyDecidedData{CallID: "1", Verdict: "allow"})
			}
			done := j.add(1, event.ToolCompleted, event.ToolCompletedData{CallID: "1", IsError: tc.isError})
			j.add(1, event.ToolRequested, req)
			j.add(1, event.ToolCompleted, event.ToolCompletedData{CallID: "1"})
			s := expectSpan(t, build(b, j))
			if s.Start != j[1].TS || s.End != done.TS || s.SpanID == s.ParentSpanID || s.ParentSpanID == (SpanID{}) {
				t.Fatalf("tool bounds or relation = %+v", s)
			}
			attrs := testAttrs(s.Attributes)
			if *attrs[attrVerdict].String != tc.verdict || *attrs[attrFingerprint].String != req.Fingerprint {
				t.Fatalf("unexpected policy attributes: %+v", attrs)
			}
			if s.Status.Message != tc.failure || (s.Status.Code == StatusError) != (tc.failure != "") {
				t.Fatalf("status = %+v, want failure %q", s.Status, tc.failure)
			}
		})
	}
}

func TestFlush(t *testing.T) {
	var j journal
	j.add(1, event.TurnStarted, event.TurnStartedData{})
	j.add(1, event.ToolRequested, event.ToolRequestedData{CallID: "call1", Tool: "fixture-tool"})
	hook := j.add(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK, StopReason: "hook"})
	j.add(2, event.TurnStarted, event.TurnStartedData{})
	j.add(2, event.PolicyDecided, event.PolicyDecidedData{CallID: "call2", Verdict: "deny"})
	now := fixtureTime.Add(time.Second)
	b := NewBuilder(Options{})
	if got := build(b, j); len(got) != 0 {
		t.Fatalf("built %d spans before flush", len(got))
	}
	spans := b.Flush(now)
	if len(spans) != 4 || len(b.Flush(now)) != 0 {
		t.Fatalf("flush produced unexpected spans: %+v", spans)
	}
	for i, s := range spans {
		wantEnd := now
		if i == 0 {
			wantEnd = hook.TS
		}
		if s.End != wantEnd || s.Status != (Status{Code: StatusError, Message: "unfinished"}) {
			t.Errorf("flush span %d = %+v; want end %v and unfinished status", i, s, wantEnd)
		}
	}
	b = NewBuilder(Options{})
	build(b, j)
	if second := b.Flush(now); !reflect.DeepEqual(spans, second) {
		t.Fatal("flush results depend on map order")
	}
}

func TestDeterministicIDs(t *testing.T) {
	j := traceFixture()
	first, second := build(NewBuilder(Options{}), j), build(NewBuilder(Options{}), j)
	if !reflect.DeepEqual(first, second) || len(first) != 2 {
		t.Fatalf("replay did not reproduce both spans: %d and %d", len(first), len(second))
	}
	tool, turn := first[0], first[1]
	traceHash := sha256.Sum256([]byte("task1"))
	turnHash := sha256.Sum256([]byte("task1|session1|1"))
	toolHash := sha256.Sum256([]byte("task1|session1|call1"))
	if turn.TraceID.String() != hex.EncodeToString(traceHash[:16]) || turn.SpanID.String() != hex.EncodeToString(turnHash[:8]) || tool.SpanID.String() != hex.EncodeToString(toolHash[:8]) {
		t.Fatalf("incorrect IDs: trace %s, turn %s, tool %s", turn.TraceID, turn.SpanID, tool.SpanID)
	}
	if tool.TraceID != turn.TraceID || tool.ParentSpanID != turn.SpanID || turn.ParentSpanID != (SpanID{}) {
		t.Fatal("trace or parent relation is broken")
	}
	gotEvents := make([]string, 0, len(turn.Events))
	for _, e := range turn.Events {
		gotEvents = append(gotEvents, e.Name)
	}
	if !slices.Equal(gotEvents, []string{"PinInjected", "CheckpointSaved", "GovernorSignal", "AttritionDetected"}) {
		t.Fatalf("turn events = %v", gotEvents)
	}
}
