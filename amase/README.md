# AMASE Workspace (`amase`)

AMASE Workspace (`amase`) is a local Go control plane that runs external coding agent CLIs (Claude Code and Codex in v0.1.0) side by side in isolated git worktrees. Instead of scraping terminal output, it connects to each agent's structured protocol (`stream-json` plus HTTP hooks for Claude Code, `app-server` JSON-RPC for Codex), evaluates every proposed tool call before execution through `toolgate/guard` and path rules, and records operational events and policy receipts in two hash-chained NDJSON journals (`events.ndjson` and `receipts.ndjson`). Before and after each turn, it takes git plumbing snapshots under hidden `refs/amase/` refs so any turn can be diffed and rewound—including changes made by shell commands—and streams live state to an embedded web UI for importing GitHub issues, comparing agent runs, and reviewing escalated tool calls.

**What it is not:** `amase` is not a container or microVM sandbox, and it is not a hosted multi-tenant service; agents execute locally on loopback (`127.0.0.1`) under your OS user account.

## Quickstart

### Requirements

- `git`
- Go `1.24` or newer (no third-party Go dependencies beyond the local `../toolgate` module)
- Node `22` (only needed to build the web UI in `ui/` into `amase/web/dist`)
- Logged-in agent CLIs on `PATH`: `claude` (Claude Code) and/or `codex` (Codex CLI)
- Authenticated GitHub CLI (`gh`) on `PATH` for importing GitHub issues in the UI

### Build from source

```bash
# 1. Build the web UI bundle embedded into the Go binary
cd ui
npm ci
npm run build

# 2. Build the static Go binary (no cgo)
cd ../amase
CGO_ENABLED=0 go build ./cmd/amase
```

If you skip building `ui/`, `amase serve` still builds and runs, serving a placeholder page stating that the UI assets are not built.

### Try on a demo repo

```bash
# Create a small Go repository with one failing test (calc.Sum) and hooks disabled
amase demo /tmp/amase-demo

# Start the local web server and UI (default bind: 127.0.0.1:7357)
amase serve --repo /tmp/amase-demo
```

`amase serve` prints a one-time boot sign-in URL (`http://127.0.0.1:7357/?t=<token>`). In the UI:

1. Open **New task**.
2. Paste a GitHub issue URL (`https://github.com/<owner>/<repo>/issues/<number>`) and click **Fetch** to populate the prompt via `gh`, or enter a prompt directly.
3. Under **Run on**, pick one or more available harnesses (unavailable agents are disabled with a reason from `GET /api/harnesses`).
4. Launch the run. Selecting multiple harnesses opens the **Compare** view with live per-agent steps, turns, duration, tokens, cache hit, shadow price, policy counts, last test run, files changed, diffs, approval cards, and one-click rewind.

### CLI commands and OTel export

```bash
# Run one or more tasks headlessly (escalated prompts are answered on stdin)
amase run --repo /tmp/amase-demo \
  --task "claude:Fix the failing test in package calc" \
  --task "codex:Fix the failing test in package calc"

# Verify the SHA-256 hash chain of receipts.ndjson
amase verify

# Audit local Claude Code JSONL transcripts (~/.claude/projects by default)
amase waste --verbose

# Export OpenTelemetry GenAI JSON traces (on `serve` or `run`; pick at most one sink)
amase serve --repo /tmp/amase-demo --otel-endpoint <collector-url>
amase run   --repo /tmp/amase-demo --task "claude:Fix calc" --otel-file /tmp/amase-traces.jsonl
amase run   --repo /tmp/amase-demo --task "claude:Fix calc" --otel-stdout
```

Add `--otel-content` on `serve` or `run` to include prompts, assistant text, and tool input/output in spans (off by default). `amase bench` measures the local runtime (see Benchmarks). `amase review` and `amase doctor` are currently registered as unimplemented stubs.

State lives outside repositories and synced folders (override with `AMASE_HOME`; defaults: `%LOCALAPPDATA%\amase` on Windows, `~/Library/Application Support/amase` on macOS, `$XDG_STATE_HOME/amase` or `~/.local/state/amase` on Linux) in `events.ndjson`, `receipts.ndjson`, `daemon.lock`, `wt/`, and `nohooks/`.

## How it works

```text
Browser UI (ui/ -> amase/web/dist)
  <── REST + SSE (/api/*, /api/events) ──> internal/api (token, Host/Origin, CSRF, CSP)
                                               │
                                               ▼
                                      internal/workspace
                                       │               │
         ┌─────────────────────────────┘               └─────────────────────────────┐
         ▼                                                                           ▼
  runtime/claude                                                               runtime/codex
  (claude -p stream-json + HTTP hooks)                                         (app-server JSON-RPC)
         │                                                                           │
         ├──► hooks.Server (PreToolUse, fail-closed)                                 │
         └──► broker.Broker (can_use_tool) ◄─────────────────────────────────────────┘
                     │
                     ▼
              internal/policy (toolgate/guard + path policy + CAVA)
               ├─ Allow / Deny ──► returned inline + receipt queued
               └─ Escalate ──────► UI approval card or CLI stdin prompt
         │
         ├──► internal/gitws (worktree/task, core.hooksPath=nohooks, refs/amase/* snapshots)
         └──► internal/store (events.ndjson + receipts.ndjson) ──► internal/telemetry (OTLP JSON)
```

## Project #4 mapping

`amase` implements the workspace model from Harkirat Singh's "Project #4: Multi-Agent Coding Workspace" (`10:51–12:24`) using direct process protocols rather than terminal wrappers, paired with pre-execution policy gating, hash-chained receipts, and git worktree rewind.

| Video requirement | What AMASE does | Status |
|---|---|---|
| `10:51` One dashboard managing multiple agents (Claude Code, Codex, Devin) | `amase serve` runs Claude Code and Codex concurrently in separate worktrees and streams live state over SSE to one UI. | Shipped in v0.1.0 (Claude Code, Codex). Planned v0.2: Gemini CLI via ACP, Devin remote API adapter. |
| `11:03` Pick the best agent for a GitHub issue or task complexity | New task sheet imports a GitHub issue (`gh issue view`, no shell), disables unavailable harnesses (`GET /api/harnesses`), starts parallel tasks (`POST /api/compare`), and renders live comparison columns. | Shipped in v0.1.0. Planned v0.2: keep-the-winner branch commit / optional PR, per-repo scoreboard. |
| `11:33–11:40` Hook into the agent process instead of terminal output | Drives `claude -p` (`stream-json` + HTTP hooks) and `codex app-server` (JSON-RPC) directly and renders structured tool cards, policy verdicts, diffs, and approval controls. | Shipped in v0.1.0. Planned v0.2: Gemini CLI (`--acp`). |
| `11:51–12:24` Expose handshake and agent-model message flow | Adapters run the protocol handshakes (`initialize`, `thread/start`) and normalize turn, text, tool, usage, and approval messages into events. | Partial in v0.1.0 (handshakes run inside adapters; timeline shows normalized events). Planned v0.2: Protocol inspector tab with live raw frames. |
| `12:13` Persistence, durability, and observability across autonomous processes | Two hash-chained journals (`events.ndjson`, `receipts.ndjson`), startup tail repair, `post-crash` snapshots, `amase verify`, and OTel GenAI trace export. | Shipped in v0.1.0. Planned v0.2: interactive resume after crash. |

## ETCSOVG Harness Card

| Dimension | Implementation on `main` |
|---|---|
| **Execution** | Spawns external agent CLIs in per-task git worktrees (`<state>/wt/<repo-id>/<task>`) with `core.hooksPath` pointed at an empty `nohooks/` directory. Codex runs in a Windows Job Object (`process_windows.go`) or POSIX process group (`process_unix.go`). Not a container or microVM. |
| **Tool** | Every tool call passes through `internal/policy` (`toolgate/guard` 16 shell rules `TG001`–`TG016` + `Lstat` path policy + CAVA fingerprints) before execution: Claude via `PreToolUse` HTTP hooks (`onFailure: "block"`) plus `can_use_tool`; Codex via `approvalPolicy: "untrusted"` and `sandbox: "workspace-write"`. |
| **Context** | `internal/hooks` loads optional `<repo>/.amase/invariants.toml` (`[[rule]]` entries capped at 200 estimated tokens) and re-injects constraints on the next turn after compaction, while `DetectAttrition` flags truncated outputs, broken JSON, and incomplete Python tracebacks on `PostToolUse`. `amase waste` audits local Claude Code transcripts. |
| **Scheduling** | `internal/workspace` serializes turns and git commands per task/repo; `amase run` and `POST /api/compare` execute multiple agent tasks concurrently with `--timeout`, `--approval-timeout` (default 10m), and `--max-usd` (where supported). Automated governor interventions (`internal/governor`) are not built yet. |
| **Observability** | Non-blocking bounded queues (`events.ndjson`, `receipts.ndjson`), SSE stream (`/api/events` with `Last-Event-ID` resume), and `internal/telemetry` OTel GenAI JSON export (`--otel-endpoint`, `--otel-file`, `--otel-stdout`; content opt-in via `--otel-content`). |
| **Verification** | Plumbing git snapshots (`pre`, `post`, `post-crash`, `undo`) under `refs/amase/` capture tracked and non-ignored untracked files including shell side effects; rewind restores and re-checks the target tree hash. `amase verify` and `GET /api/audit/verify` verify the SHA-256 receipt chain (`toolgate/ledger`). `amase review` is not built yet. |
| **Governance** | Fail-closed policy on managed sessions (hook timeout/oversize blocks; unparsed/unknown tools escalate; approval timeout denies); fail-open telemetry, pinning, and attrition checks. Loopback HTTP API enforces per-boot token (`HttpOnly; SameSite=Strict` cookie or bearer), `Host`/`Origin` allowlist, `X-AMASE-CSRF: 1`, JSON POST bodies, no CORS, and strict CSP. |

## Benchmarks

MEASURED with `amase bench` on one Windows laptop: Windows 10 19045, Intel Core i3-7020U (4 logical CPUs), go1.25.5, release build (`CGO_ENABLED=0 -trimpath -ldflags="-s -w"`), commit `a3220aa`, 2026-11-29. Method, raw JSON and reproduction steps: [benchmarks/README.md](benchmarks/README.md).

| Metric | Value |
|---|---|
| Policy decision (`p50` / `p95` / `p99`, `allocs/op`) | 10.7 µs / 104.5 µs / 180.7 µs, 35.42 allocs/op (n = 200,000) |
| In-process `PreToolUse` hook handler | 22.6 µs / 53.6 µs / 230.8 µs (n = 200,000) |
| Loopback HTTP hook round trip | 222.9 µs / 314.8 µs / 454.6 µs (n = 10,000) |
| Command-hook spawn baseline (same machine) | 16.35 ms / 19.92 ms / 21.89 ms (n = 200) |
| `toolgate` vs naive regex (download-and-execute spellings) | toolgate 11/11, regex 6/11 |
| Bash-complete rewind (snapshot, `rm -rf` + in-place edit, rewind, compare) | 6 files byte-identical, 1.03 s end to end |
| `amase waste` on the committed fixture | 0.69 ms / 0.96 ms / 1.91 ms (n = 200) |
| Daemon RSS (working set) | 12.5 MB with 0 worktrees, 13.3 MB with 3 idle worktrees |
| Binary size | 9.20 MB with the UI embedded, 8.70 MB without |

Linux, a different machine and commit: the CI `TestLatencyGate` (200,000 in-process hook calls, `ubuntu-latest`, go1.24.13, commit `8fcc57c`, run `45833859598`) measured p50 11.747 µs, p99 96.894 µs, 67 allocs/op. Numbers from one laptop are not a general claim; rerun `amase bench` on your own hardware.

## Known limitations

- **Worktree is not microVM isolation:** agents run as local OS processes with your user permissions. Path policy escalates writes outside the worktree or through symlinks/reparse points and denies credential directories, but shell execution is not sandboxed in a VM.
- **Ignored files are not snapshotted:** `gitws.Snapshot` builds trees from tracked and non-ignored untracked files (`git add -A`), so git-ignored files are excluded from turn diffs and left untouched by rewind.
- **Claude `stream-json` is projection-only:** Claude Code's `stream-json` output is a projection: it shows turns, text, tool calls, and usage, not the raw model requests, so `amase` cannot audit what was actually sent to the model. Enforcement does not depend on it—every tool call goes through a blocking `PreToolUse` HTTP hook (`onFailure: "block"`), while `can_use_tool` handles escalated approvals.
- **Governor not built yet:** `internal/governor` is not implemented; `--govern` on `amase run` accepts `off`, `shadow`, or `nudge` as a reserved flag with no automated runtime intervention. `amase review` and `amase doctor` are unimplemented stubs.
- **Windows PowerShell and `cmd` commands escalate (deny-only scan):** `toolgate` parses POSIX shell only. On Windows, Claude (`PowerShell`) and Codex wrap commands in PowerShell or `cmd`, so `amase` runs a deny-only `toolgate` scan over the raw command and unwrapped script (`-Command`/`-c`/`/c`): matching denials (`TG001`–`TG016`) are blocked, and everything else escalates to human approval. (Claude child processes on Windows also do not use the Job Object wrapper used for Codex.)
- **Codex reports no dollar price:** the Codex `app-server` adapter records token counts (`inputTokens`, `cachedInputTokens`, `cacheWriteInputTokens`, `outputTokens`) with `CostUSD` left at zero; `amase waste` audits Claude Code JSONL transcripts only.
- **No mid-session resume after crash:** after an unclean shutdown, startup repairs torn tail bytes, marks interrupted turns and expired approvals, takes `post-crash` worktree snapshots (`refs/amase/turns/.../post-crash`), and logs `possible_receipt_gap: true` for buffered items, but cannot resume live agent sessions yet (planned for v0.2).
- **Hash chains are tamper-evident, not tamper-proof:** `amase verify` detects edits, deletions, or reordering of journal records, but any local process with write access to the state directory can recompute the chain.
- **Single user, localhost only:** `amase serve` binds to `127.0.0.1`, accepts only `127.0.0.1`/`localhost` `Host` and `Origin` headers, and uses an in-memory per-boot secret; `--policy` currently accepts only `standard`.

## Claims discipline

Every performance or cost number published in this repository is tagged **MEASURED** (recorded from an explicit command with OS, hardware, and commit), **MODELED** (analytical or arithmetic estimate, never presented as a benchmark result), or **CITED** (external primary source). Modeled figures are omitted from this README until replaced by measured runs; benchmark method and raw outputs live in [`benchmarks/`](benchmarks/README.md).
