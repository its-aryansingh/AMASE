package telemetry

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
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

func TestDeniedAndOutstandingToolsFlushAtTerminalEvents(t *testing.T) {
	for _, tc := range []struct {
		name        string
		verdict     string
		terminal    event.Type
		grace       time.Duration
		wantStatus  string
		wantTurnEnd bool
	}{
		{name: "denied tool flushed at TurnCompleted", verdict: "deny", terminal: event.TurnCompleted, wantStatus: "denied", wantTurnEnd: true},
		{name: "denied tool flushed at TurnInterrupted", verdict: "deny", terminal: event.TurnInterrupted, wantStatus: "denied", wantTurnEnd: true},
		{name: "denied tool flushed at SessionEnded", verdict: "deny", terminal: event.SessionEnded, wantStatus: "denied", wantTurnEnd: true},
		{name: "outstanding allow tool flushed at TurnCompleted", verdict: "allow", terminal: event.TurnCompleted, wantStatus: "unfinished", wantTurnEnd: true},
		{name: "denied tool exports promptly during turnGrace", verdict: "deny", terminal: event.TurnCompleted, grace: 40 * time.Millisecond, wantStatus: "denied", wantTurnEnd: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBuilder(Options{})
			now := fixtureTime
			b.now = func() time.Time { return now }
			if tc.grace > 0 {
				b.setTurnGrace(tc.grace)
			}

			var j journal
			j.add(0, event.TaskCreated, event.TaskCreatedData{TaskID: "task1", Harness: "claude"})
			j.add(0, event.SessionStarted, event.SessionStartedData{Model: "claude-sonnet-4"})
			j.add(1, event.TurnStarted, event.TurnStartedData{})
			req := j.add(1, event.ToolRequested, event.ToolRequestedData{CallID: "call-term", Tool: "Bash"})
			j.add(1, event.PolicyDecided, event.PolicyDecidedData{CallID: "call-term", Verdict: tc.verdict})
			if got := build(b, j); len(got) != 0 {
				t.Fatalf("unexpected pre-terminal spans: %+v", got)
			}

			var term store.Committed
			switch tc.terminal {
			case event.TurnCompleted:
				term = committed(len(j)+1, "task1", "session1", 1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK, StopReason: "end_turn"})
			case event.TurnInterrupted:
				term = committed(len(j)+1, "task1", "session1", 1, event.TurnInterrupted, event.TurnInterruptedData{Reason: "user"})
			case event.SessionEnded:
				term = committed(len(j)+1, "task1", "session1", 0, event.SessionEnded, event.SessionEndedData{Reason: "closed"})
			}

			spans := b.Observe(term)
			var toolSpan *Span
			var turnSpan *Span
			for i := range spans {
				if spans[i].SpanID == (toolKey{sessionKey{"task1", "session1"}, "call-term"}).spanID() {
					toolSpan = &spans[i]
				} else {
					turnSpan = &spans[i]
				}
			}
			if toolSpan == nil {
				t.Fatalf("terminal event %s did not flush tool span immediately: %+v", tc.terminal, spans)
			}
			if toolSpan.Start != req.TS || toolSpan.End != term.TS {
				t.Errorf("tool span bounds = (%v, %v), want (%v, %v)", toolSpan.Start, toolSpan.End, req.TS, term.TS)
			}
			if toolSpan.Status != (Status{Code: StatusError, Message: tc.wantStatus}) {
				t.Errorf("tool span status = %+v, want %q", toolSpan.Status, tc.wantStatus)
			}
			if tc.wantTurnEnd != (turnSpan != nil) {
				t.Errorf("turnSpan present = %t, want %t", turnSpan != nil, tc.wantTurnEnd)
			}

			// Late ToolCompleted must not re-emit the flushed call.
			late := committed(len(j)+2, "task1", "session1", 1, event.ToolCompleted, event.ToolCompletedData{CallID: "call-term"})
			if got := b.Observe(late); len(got) != 0 {
				t.Fatalf("late ToolCompleted re-emitted flushed call: %+v", got)
			}
			if tc.grace > 0 {
				now = now.Add(tc.grace)
				sealed := b.sealReady(now)
				if len(sealed) != 1 || sealed[0].Status.Code != StatusUnset {
					t.Fatalf("sealReady = %+v, want 1 clean turn span", sealed)
				}
			}
		})
	}
}

func TestInclusiveInputTokens(t *testing.T) {
	for _, tc := range []struct {
		name       string
		harness    string
		model      string
		usageModel string
		wantInput  int64
	}{
		{name: "claude harness sums uncached and cache tokens", harness: "claude", model: "claude-sonnet-4", wantInput: 10 + 30 + 5},
		{name: "empty harness with claude session model sums cache tokens", model: "claude-opus-4-1", wantInput: 10 + 30 + 5},
		{name: "empty harness with claude usage model sums cache tokens", usageModel: "claude-haiku-4", wantInput: 10 + 30 + 5},
		{name: "codex harness restores cache reads without double counting writes", harness: "codex", model: "gpt-6.2-sol", wantInput: 10 + 30},
		{name: "acp harness preserves inclusive input without double counting", harness: "acp", model: "gemini-2.5-pro", wantInput: 10},
		{name: "empty harness with non-claude model preserves input", model: "gpt-5", wantInput: 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBuilder(Options{})
			var j journal
			if tc.harness != "" {
				j.add(0, event.TaskCreated, event.TaskCreatedData{TaskID: "task1", Harness: tc.harness})
			}
			if tc.model != "" {
				j.add(0, event.SessionStarted, event.SessionStartedData{Model: tc.model})
			}
			j.add(1, event.TurnStarted, event.TurnStartedData{})
			j.add(1, event.UsageReported, event.UsageReportedData{
				MessageID: "msg-1", Model: tc.usageModel, Input: 10, Output: 4, CacheRead: 30, CacheWrite: 5,
			})
			j.add(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK})

			s := expectSpan(t, build(b, j))
			attrs := testAttrs(s.Attributes)
			if got := attrs[attrInputTokens].Int; got == nil || *got != tc.wantInput {
				t.Errorf("%s = %v, want %d", attrInputTokens, got, tc.wantInput)
			}
			if got := attrs[attrCacheReadTokens].Int; got == nil || *got != 30 {
				t.Errorf("%s = %v, want 30", attrCacheReadTokens, got)
			}
			if got := attrs[attrCacheWriteTokens].Int; got == nil || *got != 5 {
				t.Errorf("%s = %v, want 5", attrCacheWriteTokens, got)
			}
		})
	}
}

func TestLateEventsDuringTurnGrace(t *testing.T) {
	b := NewBuilder(Options{Content: true})
	now := fixtureTime
	b.now = func() time.Time { return now }
	const grace = 40 * time.Millisecond
	b.setTurnGrace(grace)

	var j journal
	j.add(0, event.TaskCreated, event.TaskCreatedData{TaskID: "task1", Harness: "claude"})
	j.add(0, event.SessionStarted, event.SessionStartedData{Model: "claude-sonnet-4"})
	j.add(1, event.TurnStarted, event.TurnStartedData{Prompt: "hello"})
	j.add(1, event.TurnCompleted, event.TurnCompletedData{Status: event.StatusOK, StopReason: "end_turn", CostUSD: 0.01})
	j.add(0, event.SessionEnded, event.SessionEndedData{Reason: "done"})
	if got := build(b, j); len(got) != 0 {
		t.Fatalf("expected turn to remain open during grace, got %+v", got)
	}

	now = now.Add(20 * time.Millisecond)
	if got := b.sealReady(now); len(got) != 0 {
		t.Fatalf("sealed prematurely: %+v", got)
	}

	// Late low-priority records arrive after TurnCompleted and SessionEnded.
	seq := len(j) + 1
	for _, ev := range []store.Committed{
		committed(seq, "task1", "session1", 1, event.UsageReported, event.UsageReportedData{MessageID: "m1", Input: 7, Output: 3, CacheRead: 11, CacheWrite: 2}),
		committed(seq+1, "task1", "session1", 1, event.AttritionDetected, event.AttritionDetectedData{CallID: "c1", Kind: "truncated"}),
		committed(seq+2, "task1", "session1", 1, event.AssistantText, event.AssistantTextData{Text: "late reply"}),
	} {
		if got := b.Observe(ev); len(got) != 0 {
			t.Fatalf("unexpected span during grace: %+v", got)
		}
	}

	// Still inside bumped grace.
	now = now.Add(20 * time.Millisecond)
	if got := b.sealReady(now); len(got) != 0 {
		t.Fatalf("did not extend grace on late records: %+v", got)
	}

	// Once bumped grace expires, sealReady emits the complete turn cleanly.
	now = now.Add(grace)
	s := expectSpan(t, b.sealReady(now))
	if s.Status != (Status{}) {
		t.Fatalf("turn status = %+v, want unset", s.Status)
	}
	attrs := testAttrs(s.Attributes)
	if got := attrs[attrInputTokens].Int; got == nil || *got != 20 {
		t.Errorf("input tokens = %v, want 20", got)
	}
	if got := attrs[attrAssistantText].String; got == nil || *got != "late reply" {
		t.Errorf("assistant text = %v, want %q", got, "late reply")
	}
	if len(s.Events) != 1 || s.Events[0].Name != string(event.AttritionDetected) {
		t.Errorf("events = %+v, want AttritionDetected", s.Events)
	}
}
