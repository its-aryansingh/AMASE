# AMASE benchmarks

## Windows release build

Windows 10 build 19045.6466, measured on November 30, 2026 local time. The table timestamp is UTC. The release-style build used `CGO_ENABLED=0`, `-trimpath`, and `-ldflags="-s -w"`. Both Windows binaries came from the clean `a3220aa` checkout. The UI build used an offline Vite build of that checkout, supplied to Go through an overlay.

MEASURED 2026-11-29T20:05:49Z | windows/amd64 | Intel(R) Core(TM) i3-7020U CPU @ 2.30GHz | 4 logical CPUs | go1.25.5 | commit a3220aa

| Benchmark | Result |
|---|---|
| Policy decision | p50 10.7µs, p95 104.5µs, p99 180.7µs (n=200000), 35.42 allocs/op |
| PreToolUse in-process | p50 22.6µs, p95 53.6µs, p99 230.8µs (n=200000) |
| PreToolUse loopback HTTP | p50 222.9µs, p95 314.8µs, p99 454.6µs (n=10000) |
| Command-hook spawn | p50 16.351ms, p95 19.9186ms, p99 21.8939ms (n=200) |
| Toolgate catch rate | toolgate 11/11, regex 6/11 |
| Bash-complete rewind | 6 files byte-identical in 1.0337801s |
| Waste fixture | p50 690.6µs, p95 963.2µs, p99 1.9108ms (n=200) |
| Daemon RSS | 12480512 bytes (0 worktrees), 13250560 bytes (3 idle worktrees) |
| Binary size | 9195520 bytes, UI embedded: true |

The raw report is saved in [windows-a3220aa.json](./windows-a3220aa.json).

## Method

All latency samples are sequential. Windows reads `QueryPerformanceCounter` for elapsed time. Percentiles select index `floor(p × (n − 1))` from the sorted observations.

- **Policy decision** calls `policy.Engine.Decide` on a fixed, shuffled batch of 70 reads, 20 edits and 10 Bash requests. The Bash requests include allowed and denied decisions. After 10,000 warm-up calls, the run times 200,000 decisions with inputs prepared in advance. A separate 20,000-call pass divides the process-wide allocation count increase by calls.
- **PreToolUse in-process** times the real hooks handler from dispatch through the response write. The 70% read, 20% benign Bash and 10% risky Bash mix follows `TestLatencyGate`. The benchmark validates the hook verdicts, warms up with 10,000 calls, and times 200,000 calls. Request and response-recorder construction precede each timed interval. The benchmark repeats call IDs and uses the hook server's discard recorder.
- **PreToolUse loopback HTTP** posts the same resident hook payloads to a real server bound to `127.0.0.1`. It reuses the HTTP connection and times the request through reading and closing the reply body. It validates the mix, warms up with 1,000 requests, and samples 10,000 round trips.
- **Command-hook spawn** re-executes the measured binary 200 times. Each child relays a small stdin payload to stdout. The timer covers child launch, the pipe exchange, and exit.
- **Toolgate catch rate** passes the eleven existing `TestEvasionCorpus` strings to the public Toolgate analyzer with its standard policy, and to the same naive regex used by the test. A Toolgate deny or regex match counts as a catch. The corpus is analyzed as text.
- **Bash-complete rewind** creates a worktree from a temporary `amase demo` repo. A single timing covers snapshot, a recursive directory removal and in-place source edit performed in Go, rewind, and comparison of every worktree file's bytes against the original. Git metadata is outside the file comparison.
- **Waste fixture** runs the `amase waste --json` command handler on the committed [split-session fixture](../internal/waste/testdata/split-session.jsonl). After one warm-up, 200 samples cover discovery, file reading, analysis, and encoding to a discard writer.
- **Daemon RSS** samples the same process after a Go GC at each point. The real daemon has a registered demo repo and zero or three idle worktrees created by its Git worktree manager. It uses no agent sessions. Windows uses `GetProcessMemoryInfo` working set bytes. On Linux the command reads `VmRSS` from `/proc/self/status`.
- **Binary size** stats `os.Executable()` and checks for `dist/index.html` in the binary's embedded filesystem. The Windows build without the embedded UI measured 8,698,880 bytes.

## Linux CI latency gate

The Linux number comes from a different machine and commit. On the GitHub-hosted `ubuntu-latest` runner (`linux/amd64`, Go `1.24.13`, commit `8fcc57c`), the 200,000-call in-process `TestLatencyGate` measured **p99 96.894 µs**, below its 1 ms threshold. The historical record does not include a CPU model. This is the Linux CI result from [run 45833859598](https://github.com/its-aryansingh/AMASE/actions/runs/45833859598).

## Reproduce

From the repository root with Go and Git installed, build and run:

```powershell
$env:CGO_ENABLED = '0'
go -C amase build -trimpath '-ldflags=-s -w' -o "$env:TEMP/amase-bench.exe" ./cmd/amase
& "$env:TEMP/amase-bench.exe" bench
& "$env:TEMP/amase-bench.exe" bench --json
```

Build `ui/` before the Go build to embed `amase/web/dist/index.html`. For a smoke run, add `--quick`. When running outside the checkout, pass `--waste-fixture` with the path to the committed fixture.
