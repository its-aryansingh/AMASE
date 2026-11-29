package waste

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// WriteText renders the same audit as the JSON report in a terminal-readable form.
func WriteText(w io.Writer, audit AuditReport, verbose bool) error {
	out := bufio.NewWriter(w)
	fmt.Fprintf(out, "AMASE transcript audit | Rate source: Anthropic API list prices as of %s (%s)\n",
		audit.PricingAsOf, PricingSource)
	fmt.Fprintln(out, "Provenance: observed counts and fractions are MEASURED; random-cut baselines and USD estimates are MODELED.")
	fmt.Fprintln(out, audit.Interpretation)
	for _, report := range audit.Reports {
		fmt.Fprintf(out, "\n%q\n", report.Path)
		fmt.Fprintf(out, "  %d billed tokens (MEASURED) | %s | %d tool calls (MEASURED) | %d tool errors (MEASURED)\n",
			report.TotalTokens, displayUSD(report.TotalUSD), report.ToolCalls, report.ToolErrors)
		if report.Entries == 0 {
			fmt.Fprintln(out, "  No valid transcript records")
		} else if report.AssistantTurns == 0 {
			fmt.Fprintln(out, "  No assistant responses")
		}
		if report.SkippedLines > 0 {
			fmt.Fprintf(out, "  Skipped %d malformed lines (MEASURED)\n", report.SkippedLines)
		}
		if len(report.UnpricedModels) > 0 {
			fmt.Fprintf(out, "  No list price for %q\n", report.UnpricedModels)
		}
		if report.Signal != nil {
			fmt.Fprintf(out, "  After signal %s | random-cut baseline %s | %d tokens (MEASURED) | %s\n",
				displayMeasuredFraction(report.PostSignalFraction), displayModeledFraction(report.RandomCutFraction),
				report.PostSignalTokens, displayUSD(report.PostSignalUSD))
			if verbose {
				fmt.Fprintf(out, "  First signal %s on line %d (MEASURED)\n", report.Signal.Kind, report.Signal.Line)
			}
		} else {
			fmt.Fprintln(out, "  No warning signal")
		}
		if lag := report.TerminationLag; lag != nil {
			fmt.Fprintf(out, "  Termination-lag tail after test result on line %d (MEASURED) | %d tokens (MEASURED) | %s\n",
				lag.PassLine, lag.Tokens, displayUSD(lag.USD))
		} else {
			fmt.Fprintln(out, "  No qualifying passing test")
		}
		writeCache(out, report.CacheEvents, verbose)
	}
	s := audit.Summary
	fmt.Fprintf(out, "\n%d transcripts (MEASURED) | %d with a signal (MEASURED) | %d billed tokens (MEASURED) | %s\n",
		s.Analysed, s.WithSignal, s.TotalTokens, displayUSD(s.TotalUSD))
	fmt.Fprintf(out, "Mean after signal %s | mean random-cut baseline %s | median after signal %s\n",
		displayMeasuredFraction(s.MeanFraction), displayModeledFraction(s.MeanRandomCutFraction), displayMeasuredFraction(s.MedianFraction))
	fmt.Fprintf(out, "After signals %d tokens (MEASURED) | %s\nTermination-lag tails %d tokens (MEASURED) | %s\n",
		s.PostSignalTokens, displayUSD(s.PostSignalUSD), s.TerminationLagTokens, displayUSD(s.TerminationLagUSD))
	return out.Flush()
}

func writeCache(out *bufio.Writer, events []CacheEvent, verbose bool) {
	if len(events) == 0 {
		fmt.Fprintln(out, "  No cache rewrite pattern observed")
		return
	}
	for _, kind := range []string{"prefix_break", "ttl_expiry", "unknown_gap"} {
		var total money
		count := 0
		for _, event := range events {
			if event.Kind != kind {
				continue
			}
			count++
			total.add(event.ExtraUSD)
			if verbose {
				fmt.Fprintf(out, "  Cache %s on line %d (MEASURED) | %d rewritten tokens (MEASURED) | estimate %s\n",
					strings.ReplaceAll(kind, "_", " "), event.Line, event.RewrittenTokens, displayUSD(event.ExtraUSD))
			}
		}
		if count > 0 {
			fmt.Fprintf(out, "  Cache %s | %d events (MEASURED) | extra cost estimate %s\n",
				strings.ReplaceAll(kind, "_", " "), count, displayUSD(total.value()))
		}
	}
}

func displayMeasuredFraction(value *float64) string {
	return displayFraction(value, "MEASURED")
}

func displayModeledFraction(value *float64) string {
	return displayFraction(value, "MODELED")
}

func displayFraction(value *float64, provenance string) string {
	if value == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%% (%s)", *value*100, provenance)
}

func displayUSD(value *float64) string {
	if value == nil {
		return "unpriced"
	}
	return fmt.Sprintf("$%.6f (MODELED)", *value)
}
