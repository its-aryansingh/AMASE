package waste

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
)

const Interpretation = "Transcript diagnostics only. A signal or tail does not establish wasted work. Passing tests do not prove a correct patch."

// AuditReport is the versioned wire document returned by amase waste --json.
type AuditReport struct {
	SchemaVersion  int      `json:"schema_version"`
	PricingAsOf    string   `json:"pricing_as_of"`
	Interpretation string   `json:"interpretation"`
	Summary        Summary  `json:"summary"`
	Reports        []Report `json:"reports"`
}

type Summary struct {
	Analysed              int      `json:"analysed"`
	WithSignal            int      `json:"with_signal"`
	TotalTokens           int64    `json:"total_tokens"`
	TotalUSD              *float64 `json:"total_usd"`
	PostSignalTokens      int64    `json:"post_signal_tokens"`
	PostSignalUSD         *float64 `json:"post_signal_usd"`
	MeanFraction          *float64 `json:"mean_fraction"`
	MedianFraction        *float64 `json:"median_fraction"`
	MeanRandomCutFraction *float64 `json:"mean_random_cut_fraction"`
	TerminationLagTokens  int64    `json:"termination_lag_tokens"`
	TerminationLagUSD     *float64 `json:"termination_lag_usd"`
}

type Report struct {
	Path               string       `json:"path"`
	Entries            int          `json:"entries"`
	SkippedLines       int          `json:"skipped_lines"`
	AssistantTurns     int          `json:"assistant_turns"`
	ToolCalls          int          `json:"tool_calls"`
	ToolErrors         int          `json:"tool_errors"`
	TotalTokens        int64        `json:"total_tokens"`
	TotalUSD           *float64     `json:"total_usd"`
	Models             []string     `json:"models"`
	UnpricedModels     []string     `json:"unpriced_models"`
	Signal             *Signal      `json:"signal"`
	PostSignalTokens   int64        `json:"post_signal_tokens"`
	PostSignalUSD      *float64     `json:"post_signal_usd"`
	PostSignalFraction *float64     `json:"post_signal_fraction"`
	RandomCutFraction  *float64     `json:"random_cut_fraction"`
	TerminationLag     *Lag         `json:"termination_lag"`
	CacheEvents        []CacheEvent `json:"cache_events"`
}

// Lag describes the billed response usage strictly after a qualifying test.
type Lag struct {
	PassLine int      `json:"pass_line"`
	Tokens   int64    `json:"tokens"`
	USD      *float64 `json:"usd"`
}

// Audit reads transcripts in the supplied order and summarizes their reports.
func Audit(ctx context.Context, paths []string) (AuditReport, error) {
	output := AuditReport{
		SchemaVersion: 1, PricingAsOf: PricingAsOf, Interpretation: Interpretation,
		Reports: make([]Report, 0, len(paths)),
	}
	for _, path := range paths {
		report, err := analyzeFile(ctx, path)
		if err != nil {
			return AuditReport{}, fmt.Errorf("%q: %w", path, err)
		}
		output.Reports = append(output.Reports, report)
	}
	summary, err := summarize(output.Reports)
	output.Summary = summary
	return output, err
}

func analyzeFile(ctx context.Context, path string) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return Report{}, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil {
		return Report{}, err
	} else if !info.Mode().IsRegular() {
		return Report{}, fmt.Errorf("expected a regular transcript file")
	}
	return analyze(ctx, path, file)
}

func analyze(ctx context.Context, path string, r io.Reader) (Report, error) {
	trace, err := readTranscript(ctx, r)
	if err != nil {
		return Report{}, err
	}
	report := Report{
		Path: path, Entries: trace.entries, SkippedLines: trace.skipped,
		AssistantTurns: len(trace.responses), ToolCalls: len(trace.calls),
		Signal: firstSignal(trace.results), CacheEvents: []CacheEvent{},
	}
	if cut := terminationCut(trace); cut != nil {
		report.TerminationLag = &Lag{PassLine: *cut}
	}
	for _, result := range trace.results {
		if result.isError {
			report.ToolErrors++
		}
	}
	if err := report.addUsage(trace.responses); err != nil {
		return Report{}, err
	}
	if report.Signal != nil && report.TotalTokens > 0 {
		fraction := float64(report.PostSignalTokens) / float64(report.TotalTokens)
		report.PostSignalFraction = &fraction
		report.RandomCutFraction = randomCut(trace, report.TotalTokens)
	}
	return report, nil
}

func (r *Report) addUsage(responses []response) error {
	models, unpriced := make(map[string]bool), make(map[string]bool)
	var total, post, lag money
	var previous response
	for _, response := range responses {
		model := response.model
		if model != "" {
			models[model] = true
		}
		if response.usage == nil || response.usage.total() == 0 {
			continue
		}
		if event := cacheEvent(previous, response); event != nil {
			r.CacheEvents = append(r.CacheEvents, *event)
		}
		previous = response
		u := *response.usage
		tokens := u.total()
		if tokens > math.MaxInt64-r.TotalTokens {
			return fmt.Errorf("token total exceeds int64 at line %d", response.line)
		}
		var amount *float64
		if p, ok := responsePrice(model, u.context()); ok {
			usd := p.usd(u)
			amount = &usd
		} else {
			if model == "" {
				model = "(missing)"
			}
			unpriced[model] = true
		}
		r.TotalTokens += tokens
		total.add(amount)
		if r.Signal != nil && response.line > r.Signal.Line {
			r.PostSignalTokens += tokens
			post.add(amount)
		}
		if r.TerminationLag != nil && response.line > r.TerminationLag.PassLine {
			r.TerminationLag.Tokens += tokens
			lag.add(amount)
		}
	}
	r.TotalUSD, r.PostSignalUSD = total.value(), post.value()
	if r.TerminationLag != nil {
		r.TerminationLag.USD = lag.value()
	}
	r.Models, r.UnpricedModels = sortedKeys(models), sortedKeys(unpriced)
	return nil
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func randomCut(trace transcript, total int64) *float64 {
	// Sweep ordered responses and results once. This is the exact expectation
	// under a uniform cut over tool results, without a random seed.
	var consumed int64
	var sum float64
	next := 0
	for _, result := range trace.results {
		for next < len(trace.responses) && trace.responses[next].line <= result.line {
			if u := trace.responses[next].usage; u != nil {
				consumed += u.total()
			}
			next++
		}
		sum += float64(total-consumed) / float64(total)
	}
	mean := sum / float64(len(trace.results))
	return &mean
}

func summarize(reports []Report) (Summary, error) {
	s := Summary{Analysed: len(reports)}
	var total, post, lag money
	var fractions []float64
	var sum, baseline float64
	for _, r := range reports {
		if r.TotalTokens > math.MaxInt64-s.TotalTokens {
			return Summary{}, fmt.Errorf("combined token total exceeds int64")
		}
		s.TotalTokens += r.TotalTokens
		s.PostSignalTokens += r.PostSignalTokens
		total.add(r.TotalUSD)
		post.add(r.PostSignalUSD)
		if r.TerminationLag != nil {
			s.TerminationLagTokens += r.TerminationLag.Tokens
			lag.add(r.TerminationLag.USD)
		}
		if r.Signal != nil {
			s.WithSignal++
		}
		if r.PostSignalFraction != nil {
			fractions = append(fractions, *r.PostSignalFraction)
			sum += *r.PostSignalFraction
			baseline += *r.RandomCutFraction
		}
	}
	s.TotalUSD, s.PostSignalUSD, s.TerminationLagUSD = total.value(), post.value(), lag.value()
	if n := len(fractions); n > 0 {
		slices.Sort(fractions)
		mean, median := sum/float64(n), (fractions[(n-1)/2]+fractions[n/2])/2
		baseline := baseline / float64(n)
		s.MeanFraction, s.MedianFraction, s.MeanRandomCutFraction = &mean, &median, &baseline
	}
	return s, nil
}
