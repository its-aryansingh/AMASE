package waste

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestSplitSessionAudit(t *testing.T) {
	audit, err := Audit(t.Context(), []string{"testdata/split-session.jsonl"})
	if err != nil {
		t.Fatal(err)
	}
	r := audit.Reports[0]
	if r.Entries != 17 || r.SkippedLines != 1 || r.AssistantTurns != 7 ||
		r.TotalTokens != 7066 || r.ToolCalls != 6 || r.ToolErrors != 0 {
		t.Fatalf("unexpected accounting: %+v", r)
	}
	if r.Signal == nil || *r.Signal != (Signal{"repeat_call", 10}) || r.PostSignalTokens != 4026 {
		t.Fatalf("unexpected signal or tail: %+v, %d", r.Signal, r.PostSignalTokens)
	}
	closeTo(t, r.TotalUSD, .00888)
	closeTo(t, r.PostSignalUSD, .00339)
	closeTo(t, r.PostSignalFraction, 4026.0/7066)
	closeTo(t, r.RandomCutFraction, 21152.0/(6*7066))
	closeTo(t, audit.Summary.MeanFraction, 4026.0/7066)
	closeTo(t, audit.Summary.MeanRandomCutFraction, 21152.0/(6*7066))
	if r.TerminationLag == nil || r.TerminationLag.PassLine != 16 || r.TerminationLag.Tokens != 1008 {
		t.Fatalf("unexpected termination tail: %+v", r.TerminationLag)
	}
	closeTo(t, r.TerminationLag.USD, .00129)
	if len(r.CacheEvents) != 2 {
		t.Fatalf("expected two cache events, got %+v", r.CacheEvents)
	}
	for i, want := range []struct {
		kind string
		line int
		gap  float64
		usd  float64
	}{{"prefix_break", 9, 240, .00345}, {"ttl_expiry", 17, 361, .00115}} {
		event := r.CacheEvents[i]
		if event.Kind != want.kind || event.Line != want.line || event.RewrittenTokens != 1000 {
			t.Errorf("event %d: %+v", i, event)
		}
		closeTo(t, event.GapSeconds, want.gap)
		closeTo(t, event.ExtraUSD, want.usd)
	}
	if len(r.UnpricedModels) != 0 || len(r.Models) != 3 {
		t.Fatalf("unexpected models: %v unpriced: %v", r.Models, r.UnpricedModels)
	}

	var text bytes.Buffer
	if err := WriteText(&text, audit, true); err != nil {
		t.Fatal(err)
	}
	output := text.String()
	for _, want := range []string{
		"Rate source: Anthropic API list prices as of " + PricingAsOf + " (" + PricingSource + ")",
		"7066 billed tokens (MEASURED) | $0.008880 (MODELED) | 6 tool calls (MEASURED) | 0 tool errors (MEASURED)",
		"Skipped 1 malformed lines (MEASURED)",
		"After signal 57.0% (MEASURED) | random-cut baseline 49.9% (MODELED) | 4026 tokens (MEASURED) | $0.003390 (MODELED)",
		"First signal repeat_call on line 10 (MEASURED)",
		"Termination-lag tail after test result on line 16 (MEASURED) | 1008 tokens (MEASURED) | $0.001290 (MODELED)",
		"Cache prefix break on line 9 (MEASURED) | 1000 rewritten tokens (MEASURED) | estimate $0.003450 (MODELED)",
		"Cache prefix break | 1 events (MEASURED) | extra cost estimate $0.003450 (MODELED)",
		"Cache ttl expiry | 1 events (MEASURED) | extra cost estimate $0.001150 (MODELED)",
		"1 transcripts (MEASURED) | 1 with a signal (MEASURED) | 7066 billed tokens (MEASURED) | $0.008880 (MODELED)",
		"Mean after signal 57.0% (MEASURED) | mean random-cut baseline 49.9% (MODELED) | median after signal 57.0% (MEASURED)",
		"After signals 4026 tokens (MEASURED) | $0.003390 (MODELED)",
		"Termination-lag tails 1008 tokens (MEASURED) | $0.001290 (MODELED)",
		"Passing tests do not prove a correct patch",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("text missing %q:\n%s", want, output)
		}
	}
	for _, absent := range []string{"GAIA", "config.txt", "configurable log prefix"} {
		if strings.Contains(output, absent) {
			t.Errorf("text unexpectedly includes %q", absent)
		}
	}
}

func TestJSONUnknownPricingAndEmptyReport(t *testing.T) {
	input := strings.Join([]string{
		"{\"type\":\"assistant\",\"message\":{\"id\":\"one\",\"model\":\"claude-haiku-4-5\",\"usage\":{\"input_tokens\":2}}}",
		"{\"type\":\"assistant\",\"message\":{\"id\":\"two\",\"model\":\"unknown-model\",\"usage\":{\"input_tokens\":3}}}",
		"{\"type\":\"assistant\",\"message\":{\"id\":\"three\",\"usage\":{\"input_tokens\":4}}}",
		"{\"type\":\"assistant\",\"message\":{\"id\":\"four\",\"model\":\"metadata-only\"}}",
	}, "\n")
	r, err := analyze(t.Context(), "mixed.jsonl", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if r.TotalTokens != 9 || r.TotalUSD != nil ||
		!reflect.DeepEqual(r.UnpricedModels, []string{"(missing)", "unknown-model"}) {
		t.Fatalf("unexpected unknown pricing: %+v", r)
	}
	summary, err := summarize([]Report{r})
	if err != nil || summary.TotalUSD != nil || summary.MeanFraction != nil {
		t.Fatalf("unexpected summary: %+v, %v", summary, err)
	}
	closeTo(t, r.PostSignalUSD, 0)

	empty, err := analyze(t.Context(), "empty.jsonl", strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"signal": "null", "termination_lag": "null", "post_signal_fraction": "null",
		"random_cut_fraction": "null", "cache_events": "[]", "models": "[]",
		"unpriced_models": "[]", "total_usd": "0",
	} {
		if got := string(fields[key]); got != want {
			t.Errorf("JSON %s = %q, want %q", key, got, want)
		}
	}

	var text bytes.Buffer
	if err := WriteText(&text, AuditReport{
		SchemaVersion:  1,
		PricingAsOf:    PricingAsOf,
		Interpretation: Interpretation,
		Summary:        summary,
		Reports:        []Report{r},
	}, false); err != nil {
		t.Fatal(err)
	}
	unpricedText := text.String()
	for _, want := range []string{
		PricingAsOf,
		PricingSource,
		"9 billed tokens (MEASURED) | unpriced | 0 tool calls (MEASURED) | 0 tool errors (MEASURED)",
		"Mean after signal n/a | mean random-cut baseline n/a | median after signal n/a",
	} {
		if !strings.Contains(unpricedText, want) {
			t.Errorf("unpriced text missing %q:\n%s", want, unpricedText)
		}
	}
}

func closeTo(t *testing.T, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-12 {
		if got == nil {
			t.Fatalf("got nil, want %.12g", want)
		}
		t.Fatalf("got %.12g, want %.12g", *got, want)
	}
}
