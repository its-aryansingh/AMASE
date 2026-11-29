package waste

import (
	"context"
	"errors"
	"fmt"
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

func TestBashResultFingerprintUsesCompletion(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		metadata      [3]string
		wantRepeat    bool
	}{
		{"different test outcomes", "go test", [3]string{`{"exitCode":0}`, `{"exitCode":1}`, `{"exitCode":0}`}, false},
		{"different non-test outcomes", "git show", [3]string{`{"exitCode":0}`, `{"exitCode":1}`, `{"exitCode":0}`}, false},
		{"different failing codes", "go test", [3]string{`{"exitCode":1}`, `{"exitCode":2}`, `{"exitCode":1}`}, false},
		{"interrupted vs background vs completed", "git show", [3]string{`{"interrupted":true}`, `{"backgroundTaskId":"b1"}`, `{"exitCode":0}`}, false},
		{"identical failing completions", "go test", [3]string{`{"exitCode":1}`, `{"exitCode":1}`, `{"exitCode":1}`}, true},
		{"identical passing completions", "go test", [3]string{`{"exitCode":0}`, `{"exitCode":0}`, `{"exitCode":0}`}, true},
		{"background ids normalize", "git show", [3]string{`{"backgroundTaskId":"b1"}`, `{"backgroundTaskId":"b2"}`, `{"backgroundTaskId":"b3"}`}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input strings.Builder
			for i, meta := range tc.metadata {
				id := fmt.Sprintf("toolu_%d", i)
				fmt.Fprintf(&input, "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"id\":%q,\"name\":\"Bash\",\"input\":{\"command\":%q}}]}}\n", id, tc.command)
				fmt.Fprintf(&input, "{\"type\":\"user\",\"toolUseResult\":%s,\"message\":{\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":%q,\"content\":\"same output\"}]}}\n", meta, id)
			}
			r, err := analyze(t.Context(), "bash.jsonl", strings.NewReader(input.String()))
			if err != nil {
				t.Fatal(err)
			}
			if r.ToolCalls != 3 || r.ToolErrors != 0 || (r.Signal != nil) != tc.wantRepeat {
				t.Fatalf("unexpected result accounting: %+v", r)
			}
			if r.Signal != nil && *r.Signal != (Signal{Kind: "repeat_call", Line: 6}) {
				t.Fatalf("unexpected repeat: %+v", r.Signal)
			}
		})
	}
}

func TestSingleToolResultRowRetainsMetadataWithTextBlock(t *testing.T) {
	var threeCalls strings.Builder
	for i, code := range []int{0, 1, 0} {
		id := fmt.Sprintf("toolu_%d", i)
		fmt.Fprintf(&threeCalls, "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"id\":%q,\"name\":\"Bash\",\"input\":{\"command\":\"go test ./...\"}}]}}\n", id)
		fmt.Fprintf(&threeCalls, "{\"type\":\"user\",\"toolUseResult\":{\"exitCode\":%d},\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"stdout captured\"},{\"type\":\"tool_result\",\"tool_use_id\":%q,\"content\":\"same output\"}]}}\n", code, id)
	}
	r, err := analyze(t.Context(), "mixed-row.jsonl", strings.NewReader(threeCalls.String()))
	if err != nil {
		t.Fatal(err)
	}
	if r.Signal != nil {
		t.Fatalf("expected no repeat_call when exit codes differ, got %+v", r.Signal)
	}

	failing := "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"id\":\"toolu_fail\",\"name\":\"Bash\",\"input\":{\"command\":\"go test ./...\"}}]}}\n" +
		"{\"type\":\"user\",\"toolUseResult\":{\"exitCode\":1},\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"note\"},{\"type\":\"tool_result\",\"tool_use_id\":\"toolu_fail\",\"content\":\"same output\"}]}}\n"
	failReport, err := analyze(t.Context(), "fail-row.jsonl", strings.NewReader(failing))
	if err != nil {
		t.Fatal(err)
	}
	if failReport.TerminationLag != nil {
		t.Fatalf("failed go test row should not start termination lag: %+v", failReport.TerminationLag)
	}

	multiResult := "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"id\":\"t1\",\"name\":\"Bash\",\"input\":{\"command\":\"go test\"}},{\"type\":\"tool_use\",\"id\":\"t2\",\"name\":\"Bash\",\"input\":{\"command\":\"go test\"}}]}}\n" +
		"{\"type\":\"user\",\"toolUseResult\":{\"exitCode\":1},\"message\":{\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":\"t1\",\"content\":\"ok\"},{\"type\":\"tool_result\",\"tool_use_id\":\"t2\",\"content\":\"ok\"}]}}\n"
	multiTrace, err := readTranscript(t.Context(), strings.NewReader(multiResult))
	if err != nil {
		t.Fatal(err)
	}
	if len(multiTrace.results) != 2 || multiTrace.results[0].test != testPassed || multiTrace.results[1].test != testPassed {
		t.Fatalf("multi-tool_result row should ignore ambiguous row metadata: %+v", multiTrace.results)
	}
}

func TestRowMetadataIgnoresUnlinkableToolResults(t *testing.T) {
	const call = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"test","name":"Bash","input":{"command":"go test"}}]}}`
	const result = `{"type":"tool_result","tool_use_id":"test","content":"ok"}`
	for _, tc := range []struct {
		name   string
		block  string
		status testOutcome
	}{
		{"text block", `{"type":"text","text":"note"}`, testFailed},
		{"unknown result ID", `{"type":"tool_result","tool_use_id":"orphan"}`, testPassed},
		{"numeric result ID", `{"type":"tool_result","tool_use_id":123}`, testPassed},
		{"object result ID", `{"type":"tool_result","tool_use_id":{}}`, testPassed},
		{"missing result ID", `{"type":"tool_result"}`, testPassed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := fmt.Sprintf(`{"type":"user","toolUseResult":{"exitCode":1},"message":{"content":[%s,%s]}}`, result, tc.block)
			trace, err := readTranscript(t.Context(), strings.NewReader(call+"\n"+row))
			if err != nil {
				t.Fatal(err)
			}
			if len(trace.results) != 1 {
				t.Fatalf("got %d results, want 1", len(trace.results))
			}
			if got := trace.results[0].test; got != tc.status {
				t.Errorf("test outcome=%v, want %v", got, tc.status)
			}
		})
	}
}
