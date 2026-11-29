package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/its-aryansingh/amase/internal/policy"
	amruntime "github.com/its-aryansingh/amase/internal/runtime"
)

type benchLatency struct {
	Samples int   `json:"samples"`
	P50NS   int64 `json:"p50_ns"`
	P95NS   int64 `json:"p95_ns"`
	P99NS   int64 `json:"p99_ns"`
}

type benchClock struct {
	name      string
	tick      func() int64
	frequency int64
}

func (c benchClock) since(start int64) time.Duration {
	ticks := c.tick() - start
	return time.Duration(float64(ticks) * float64(time.Second) / float64(c.frequency))
}

func (l benchLatency) String() string {
	return fmt.Sprintf("p50 %s, p95 %s, p99 %s (n=%d)",
		time.Duration(l.P50NS), time.Duration(l.P95NS), time.Duration(l.P99NS), l.Samples)
}

// summarizeBenchLatency uses the same indexed percentile as TestLatencyGate.
// It sorts the samples in place.
func summarizeBenchLatency(samples []time.Duration) benchLatency {
	if len(samples) == 0 {
		return benchLatency{}
	}
	slices.Sort(samples)
	last := len(samples) - 1
	return benchLatency{len(samples), samples[last*50/100].Nanoseconds(),
		samples[last*95/100].Nanoseconds(), samples[last*99/100].Nanoseconds()}
}

type benchSizes struct {
	policy, hook, loopback, spawn, waste, allocs int
	warmPolicy, warmHook, warmLoopback           int
}

func benchSampleSizes(quick bool) benchSizes {
	if quick {
		return benchSizes{policy: 100, hook: 100, loopback: 100, spawn: 3, waste: 3, allocs: 100, warmPolicy: 10}
	}
	return benchSizes{policy: 200_000, hook: 200_000, loopback: 10_000, spawn: 200, waste: 200, allocs: 20_000,
		warmPolicy: 10_000, warmHook: 10_000, warmLoopback: 1_000}
}

func sampleBench(ctx context.Context, warm, count int, call func(i int) (time.Duration, error)) (benchLatency, error) {
	samples := make([]time.Duration, count)
	for i := range warm + count {
		if err := ctx.Err(); err != nil {
			return benchLatency{}, err
		}
		d, err := call(i)
		if err != nil {
			return benchLatency{}, fmt.Errorf("call %d: %w", i+1, err)
		}
		if i >= warm {
			samples[i-warm] = d
		}
	}
	return summarizeBenchLatency(samples), nil
}

type benchCall struct {
	req  amruntime.ApprovalRequest
	want amruntime.Verdict
}

func benchToolCall(tool string, fields map[string]string, want amruntime.Verdict) benchCall {
	// A map of strings always marshals to JSON.
	input, _ := json.Marshal(fields)
	return benchCall{amruntime.ApprovalRequest{
		SessionID: "bench-session", Turn: 1, Source: amruntime.SourcePreToolUse, Tool: tool, Input: input,
	}, want}
}

func benchReadCalls(root string) []benchCall {
	return []benchCall{
		benchToolCall("Read", map[string]string{"file_path": filepath.Join(root, "calc", "calc.go")}, amruntime.Allow),
		benchToolCall("Glob", map[string]string{"pattern": "**/*.go"}, amruntime.Allow),
		benchToolCall("Grep", map[string]string{"pattern": "func Add", "path": root}, amruntime.Allow),
		benchToolCall("Read", map[string]string{"file_path": filepath.Join(root, "README.md")}, amruntime.Allow),
	}
}

func benchBashCalls(commands []string, want amruntime.Verdict) []benchCall {
	calls := make([]benchCall, 0, len(commands))
	for _, command := range commands {
		calls = append(calls, benchToolCall("Bash", map[string]string{"command": command}, want))
	}
	return calls
}

func benchBenignBash() []benchCall {
	return benchBashCalls([]string{"echo amase-probe > probe.txt", "go test ./...", "git status", "ls -la calc"}, amruntime.Allow)
}

func benchMix(reads, middle, tail []benchCall) []benchCall {
	mix := make([]benchCall, 0, 100)
	counts := [...]int{70, 20, 10}
	for i, group := range [][]benchCall{reads, middle, tail} {
		for j := range counts[i] {
			mix = append(mix, group[j%len(group)])
		}
	}
	rand.New(rand.NewPCG(4, 15)).Shuffle(len(mix), func(i, j int) { mix[i], mix[j] = mix[j], mix[i] })
	return mix
}

func measureBenchPolicy(ctx context.Context, clock benchClock, engine *policy.Engine, ws policy.Workspace, sizes benchSizes) (benchLatency, float64, error) {
	edit := benchToolCall("Edit", map[string]string{
		"file_path":  filepath.Join(ws.Root, "calc", "calc.go"),
		"old_string": "for i := 1;", "new_string": "for i := 0;",
	}, amruntime.Allow)
	shell := append(benchBenignBash(), benchBashCalls(benchEvasionCorpus[:1], amruntime.Deny)...)
	mix := benchMix(benchReadCalls(ws.Root), []benchCall{edit}, shell)
	for _, c := range mix {
		if got := engine.Decide(c.req, ws).Verdict; got != c.want {
			return benchLatency{}, 0, fmt.Errorf("%s verdict = %s, want %s", c.req.Tool, got, c.want)
		}
	}
	latency, err := sampleBench(ctx, sizes.warmPolicy, sizes.policy, func(i int) (time.Duration, error) {
		req := mix[i%len(mix)].req
		start := clock.tick()
		engine.Decide(req, ws)
		return clock.since(start), nil
	})
	if err != nil {
		return benchLatency{}, 0, err
	}

	// Count allocations in a separate pass so allocation instrumentation is
	// outside the decision latency samples.
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := range sizes.allocs {
		engine.Decide(mix[i%len(mix)].req, ws)
	}
	runtime.ReadMemStats(&after)
	return latency, float64(after.Mallocs-before.Mallocs) / float64(sizes.allocs), nil
}

func measureBenchSpawn(ctx context.Context, clock benchClock, exe string, sizes benchSizes) (benchLatency, error) {
	const relayInput = "{\"probe\":\"amase bench\"}\n"
	return sampleBench(ctx, 0, sizes.spawn, func(_ int) (time.Duration, error) {
		cmd := exec.CommandContext(ctx, exe, "bench", benchRelayFlag)
		cmd.Stdin = strings.NewReader(relayInput)
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		start := clock.tick()
		err := cmd.Run()
		elapsed := clock.since(start)
		if err != nil {
			return 0, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		if out.String() != relayInput {
			return 0, fmt.Errorf("unexpected relay output %q", out.String())
		}
		return elapsed, nil
	})
}

func measureBenchWaste(ctx context.Context, clock benchClock, fixture string, sizes benchSizes) (benchLatency, error) {
	return sampleBench(ctx, 1, sizes.waste, func(_ int) (time.Duration, error) {
		var stderr bytes.Buffer
		start := clock.tick()
		code := cmdWaste([]string{"--json", fixture}, io.Discard, &stderr)
		elapsed := clock.since(start)
		if code != exitOK {
			return 0, fmt.Errorf("amase waste exited %d: %s", code, strings.TrimSpace(stderr.String()))
		}
		return elapsed, nil
	})
}
