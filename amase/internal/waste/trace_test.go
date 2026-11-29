package waste

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTranscriptSplitAndResultReplay(t *testing.T) {
	input := "\xef\xbb\xbf" + `{"type":"assistant","message":{"id":"msg_one","model":"claude-sonnet-5","usage":{"input_tokens":6},"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"jest"}}]}}
{"type":"assistant","message":{"id":"msg_one","usage":{"input_tokens":"invalid","output_tokens":4}}}
{"type":"assistant","message":{"id":"msg_one","content":[{"type":"text","text":"` + strings.Repeat("large block ", 10_000) + `"}]}}
{"type":"user","toolUseResult":{"interrupted":true},"message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"interrupted"}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"replayed"},{"type":"tool_result","tool_use_id":"missing","is_error":true,"content":"orphan"}]}}

{} trailing junk
not JSON
{"type":"system"}`
	r, err := analyze(t.Context(), "sample.jsonl", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if r.Entries != 6 || r.SkippedLines != 2 || r.AssistantTurns != 1 ||
		r.TotalTokens != 10 || r.ToolCalls != 1 || r.ToolErrors != 1 ||
		r.Signal != nil || r.TerminationLag != nil {
		t.Fatalf("unexpected transcript report: %+v", r)
	}
	closeTo(t, r.TotalUSD, .000052)
}

func TestOnlyLaterMutationInvalidatesPassingResult(t *testing.T) {
	const calls = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"test","name":"Bash","input":{"command":"go test"}},{"type":"tool_use","id":"edit","name":"Edit","input":{"file_path":"main.go"}}]}}`
	const test = `{"type":"tool_result","tool_use_id":"test","is_error":false}`
	const edit = `{"type":"tool_result","tool_use_id":"edit","is_error":false}`
	for _, tc := range []struct {
		results string
		wantLag bool
	}{{edit + "," + test, true}, {test + "," + edit, false}} {
		input := calls + "\n" + `{"type":"user","message":{"content":[` + tc.results + "]}}"
		trace, err := readTranscript(t.Context(), strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		cut := terminationCut(trace)
		if (cut != nil) != tc.wantLag || (cut != nil && *cut != 2) {
			t.Errorf("parallel result cut = %v, want lag = %v for %s", cut, tc.wantLag, tc.results)
		}
	}
}

func TestAuditCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Audit(ctx, []string{"testdata/split-session.jsonl"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("audit error = %v, want context canceled", err)
	}
	if _, err := readTranscript(ctx, strings.NewReader("{}")); !errors.Is(err, context.Canceled) {
		t.Fatalf("read error = %v, want context canceled", err)
	}
}

func TestMalformedMessageEnvelope(t *testing.T) {
	input := `{"type":"assistant","message":null}
{"type":"assistant","message":"raw string"}
{"type":"assistant","message":[]}
{"type":"assistant","message":{"id":123}}
{"type":"assistant"}
{"type":"user","message":42}
{"type":"user","message":{"content":"continue"}}
{"type":"assistant","message":{"id":"msg_1","model":"claude-sonnet-5","usage":{"input_tokens":7}}}
{"type":"system"}`
	r, err := analyze(t.Context(), "envelopes.jsonl", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if r.Entries != 3 || r.SkippedLines != 6 || r.AssistantTurns != 1 || r.TotalTokens != 7 {
		t.Fatalf("unexpected envelope accounting: %+v", r)
	}
}
