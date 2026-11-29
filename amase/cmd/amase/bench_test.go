package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/policy"
)

func TestMain(m *testing.M) {
	// The test binary re-execs itself through the same command and relay as amase.
	if slices.Equal(os.Args[1:], []string{"bench", benchRelayFlag}) {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func TestBenchPercentiles(t *testing.T) {
	samples := make([]time.Duration, 101)
	for i := range samples {
		samples[i] = time.Duration(100 - i)
	}
	for _, tc := range []struct {
		name    string
		samples []time.Duration
		want    benchLatency
	}{
		{"unsorted", samples, benchLatency{101, 50, 95, 99}},
		{"small", []time.Duration{300, 100, 200}, benchLatency{3, 200, 200, 200}},
		{"single", []time.Duration{123}, benchLatency{1, 123, 123, 123}},
		{"empty", nil, benchLatency{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := summarizeBenchLatency(tc.samples); got != tc.want {
				t.Errorf("percentiles = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestBenchRegexComparison(t *testing.T) {
	dir := t.TempDir()
	got := measureBenchCatch(policy.Workspace{Root: dir, Home: filepath.Join(dir, "home")})
	if want := (benchCatchRate{Toolgate: 11, Regex: 6, Total: 11}); got != want {
		t.Errorf("catch rate = %+v, want %+v", got, want)
	}
}

func TestBenchQuick(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"bench", "--quick", "--json"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("amase bench --quick exited %d: %s", code, &stderr)
	}
	var report benchReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if !report.Quick || report.Host.OS == "" || report.Host.CPU == "" || report.Host.LogicalCPUs < 1 ||
		report.Host.Go == "" || report.Host.Commit == "" || report.Timer == "" || report.MeasuredAt.IsZero() || report.Binary.Bytes <= 0 {
		t.Fatalf("incomplete report metadata: %+v", report)
	}
	for _, row := range []struct {
		name    string
		latency benchLatency
		count   int
	}{
		{"policy", report.Policy, 100},
		{"direct", report.InProcess, 100},
		{"loopback", report.Loopback, 100},
		{"spawn", report.Spawn, 3},
		{"waste", report.Waste, 3},
	} {
		l := row.latency
		if l.Samples != row.count || l.P50NS <= 0 || l.P50NS > l.P95NS || l.P95NS > l.P99NS {
			t.Errorf("%s: invalid latency %+v", row.name, l)
		}
	}
	if report.Rewind.Files < 2 || report.Rewind.ElapsedNS <= 0 || report.PolicyAllocs <= 0 {
		t.Errorf("incomplete rewind or policy allocation samples: %+v", report)
	}
	if rss := report.RSS; rss.Unavailable == "" &&
		(rss.ZeroWorktrees == nil || rss.ThreeWorktrees == nil || *rss.ZeroWorktrees == 0 || *rss.ThreeWorktrees == 0) {
		t.Errorf("invalid RSS: %+v", rss)
	}
	stdout.Reset()
	if err := report.writeTable(&stdout); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stdout.String(), "MEASURED ") || !strings.Contains(stdout.String(), "| Toolgate catch rate | toolgate 11/11, regex 6/11 |") {
		t.Errorf("unexpected table:\n%s", &stdout)
	}
}
