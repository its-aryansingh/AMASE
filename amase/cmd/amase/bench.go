package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/its-aryansingh/amase/internal/gitws"
	"github.com/its-aryansingh/amase/internal/policy"
	"github.com/its-aryansingh/amase/web"
)

const benchRelayFlag = "--relay"

type benchReport struct {
	MeasuredAt   time.Time      `json:"measured_at"`
	Host         benchHost      `json:"host"`
	Timer        string         `json:"timer"`
	Quick        bool           `json:"quick"`
	Policy       benchLatency   `json:"policy_decision"`
	PolicyAllocs float64        `json:"policy_allocs_per_op"`
	InProcess    benchLatency   `json:"pre_tool_use_in_process"`
	Loopback     benchLatency   `json:"pre_tool_use_loopback_http"`
	Spawn        benchLatency   `json:"command_hook_spawn"`
	Catch        benchCatchRate `json:"toolgate_catch_rate"`
	Rewind       benchRewind    `json:"bash_complete_rewind"`
	Waste        benchLatency   `json:"waste_fixture"`
	RSS          benchRSS       `json:"daemon_rss"`
	Binary       benchBinary    `json:"binary"`
}

type benchBinary struct {
	Bytes      int64 `json:"bytes"`
	UIEmbedded bool  `json:"ui_embedded"`
}

func cmdBench(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == benchRelayFlag {
		if _, err := io.Copy(stdout, os.Stdin); err != nil {
			fmt.Fprintln(stderr, "amase bench relay:", err)
			return exitCheck
		}
		return exitOK
	}

	flags := flag.NewFlagSet("bench", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "emit the measured report as JSON")
	quick := flags.Bool("quick", false, "run with fewer samples")
	wasteFixture := flags.String("waste-fixture", "", "path to the committed split-session.jsonl fixture")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return exitOK
	} else if err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "amase bench: unexpected positional arguments")
		return exitUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	report, err := runBench(ctx, *quick, *wasteFixture)
	if err == nil {
		if *asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			err = enc.Encode(report)
		} else {
			err = report.writeTable(stdout)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "amase bench:", err)
		return exitCheck
	}
	return exitOK
}

func runBench(ctx context.Context, quick bool, fixture string) (_ benchReport, err error) {
	r := benchReport{MeasuredAt: time.Now().UTC(), Quick: quick}
	exe, err := os.Executable()
	if err != nil {
		return r, err
	}
	info, err := os.Stat(exe)
	if err != nil {
		return r, err
	}
	_, uiErr := fs.Stat(web.Content, "dist/index.html")
	r.Binary = benchBinary{Bytes: info.Size(), UIEmbedded: uiErr == nil}
	fixture, err = findBenchWasteFixture(fixture, exe)
	if err != nil {
		return r, err
	}

	temp, err := os.MkdirTemp("", "amase-bench-")
	if err != nil {
		return r, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(temp)) }()
	layout, repo, err := makeBenchRepo(ctx, temp)
	if err != nil {
		return r, fmt.Errorf("demo repository: %w", err)
	}
	r.Host = measureBenchHost(ctx, gitws.Git{NoHooks: layout.NoHooks()})
	clock, err := newBenchClock()
	if err != nil {
		return r, fmt.Errorf("benchmark clock: %w", err)
	}
	r.Timer = clock.name
	if r.RSS, err = measureBenchRSS(ctx, layout, repo); err != nil {
		return r, fmt.Errorf("daemon RSS: %w", err)
	}

	sizes := benchSampleSizes(quick)
	ws := policy.Workspace{Root: repo, Home: filepath.Join(temp, "home")}
	engine := policy.NewEngine()
	r.Policy, r.PolicyAllocs, err = measureBenchPolicy(ctx, clock, engine, ws, sizes)
	if err != nil {
		return r, fmt.Errorf("policy decision: %w", err)
	}
	r.InProcess, r.Loopback, err = measureBenchHooks(ctx, clock, engine, ws, sizes)
	if err != nil {
		return r, err
	}
	if r.Spawn, err = measureBenchSpawn(ctx, clock, exe, sizes); err != nil {
		return r, fmt.Errorf("command-hook spawn: %w", err)
	}
	r.Catch = measureBenchCatch(ws)
	if r.Rewind, err = proveBenchRewind(ctx, clock, layout, repo); err != nil {
		return r, fmt.Errorf("rewind proof: %w", err)
	}
	if r.Waste, err = measureBenchWaste(ctx, clock, fixture, sizes); err != nil {
		return r, fmt.Errorf("waste fixture: %w", err)
	}
	return r, nil
}

const benchWasteFixture = "internal/waste/testdata/split-session.jsonl"

func findBenchWasteFixture(explicit, exe string) (string, error) {
	if explicit != "" {
		path, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("waste fixture must be a regular file: %s", path)
		}
		return path, nil
	}
	cwd, _ := os.Getwd()
	for _, start := range []string{cwd, filepath.Dir(exe)} {
		for dir := start; dir != ""; dir = filepath.Dir(dir) {
			for _, prefix := range []string{"", "amase"} {
				p := filepath.Join(dir, prefix, filepath.FromSlash(benchWasteFixture))
				if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
					return p, nil
				}
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	return "", fmt.Errorf("cannot find %s; run from the source checkout or use --waste-fixture", benchWasteFixture)
}

func (r benchReport) writeTable(w io.Writer) error {
	var out strings.Builder
	fmt.Fprintf(&out, "MEASURED %s | %s/%s | %s | %d logical CPUs | %s | commit %s",
		r.MeasuredAt.Format(time.RFC3339), r.Host.OS, r.Host.Arch, r.Host.CPU,
		r.Host.LogicalCPUs, r.Host.Go, r.Host.Commit)
	if r.Host.BuildDirty {
		out.WriteString(" (dirty build)")
	}
	if r.Quick {
		out.WriteString(" | quick")
	}
	out.WriteString("\n\n| Benchmark | Result |\n|---|---|\n")
	fmt.Fprintf(&out, "| Policy decision | %s, %.2f allocs/op |\n", r.Policy, r.PolicyAllocs)
	fmt.Fprintf(&out, "| PreToolUse in-process | %s |\n", r.InProcess)
	fmt.Fprintf(&out, "| PreToolUse loopback HTTP | %s |\n", r.Loopback)
	fmt.Fprintf(&out, "| Command-hook spawn | %s |\n", r.Spawn)
	fmt.Fprintf(&out, "| Toolgate catch rate | toolgate %d/%d, regex %d/%d |\n",
		r.Catch.Toolgate, r.Catch.Total, r.Catch.Regex, r.Catch.Total)
	fmt.Fprintf(&out, "| Bash-complete rewind | %d files byte-identical in %s |\n",
		r.Rewind.Files, time.Duration(r.Rewind.ElapsedNS))
	fmt.Fprintf(&out, "| Waste fixture | %s |\n", r.Waste)
	fmt.Fprintf(&out, "| Daemon RSS | %s |\n", r.RSS)
	fmt.Fprintf(&out, "| Binary size | %d bytes, UI embedded: %t |\n", r.Binary.Bytes, r.Binary.UIEmbedded)
	_, err := io.WriteString(w, out.String())
	return err
}
