# AMASE transcript audit

Run `amase waste --help` for usage. Pass local Claude Code JSONL files, directories, or a mix. With no paths, the command searches `~/.claude/projects`. Directory discovery is recursive and lexically sorted within each argument. Explicit files may have any extension. Repeated absolute paths are included once. Missing or unreadable explicit inputs and an empty search exit with code 2. An empty transcript produces a report with zero records.

The command prints a terminal report by default. Use `--json` for a single JSON document and `--verbose` (`-v`) for signal locations and individual cache estimates in text. `--limit N` (`-n`) analyses the last N discovered paths. A limit of zero includes all paths. `--threshold F` (`-t`) exits with code 1 when the mean post-signal fraction is greater than F, where F is in [0, 1]. The report is still emitted. Successful reports below or equal to the threshold, and reports with no mean, exit with code 0.

## Measurement

- **Response usage.** For each nonempty `message.id`, take the latest valid value of each reported usage counter and count those values once. This preserves input counters when a later split line supplies only output usage. The response is located at its first line. The latest nonempty model and first valid timestamp are retained across its split lines. ID-less assistant records are counted individually because the file cannot identify them as duplicates. Blank lines are ignored and malformed records are counted so an in-progress transcript remains readable.
- **Tools and signals.** Use the first occurrence of each tool ID and its first subsequent matching result. The first warning comes from two consecutive explicit `is_error: true` results, three distinct tool IDs with the same canonical request and result hash, or three successful edit → failed Bash test cycles on one file. A successful read of the file or an unattributable edit/test resets its tracked cycle. When patterns tie on a result, tool errors take precedence over exact loops, followed by edit cycles.
- **Random-cut baseline.** The post-signal tail includes billed responses starting strictly after the signal. On each transcript with a signal and positive billed usage, choose uniformly among all linked tool-result positions, including the last. The baseline is the exact average token fraction after those cuts. The summary averages the measured and baseline fractions across the same transcripts, weighting each transcript equally.
- **Termination-lag proxy.** The tail starts after the first qualifying passing Bash test result with no later observed file mutation. The shell parser recognizes foreground test runs and excludes status-masking pipelines, background or interrupted runs, and listing or collection commands. Bash status uses structured result metadata when available, with a narrow nonzero exit-line fallback for Bash only. Tool error counts always use `is_error`. File mutations cover dedicated edit tools and recognizable shell writes, including output redirects. Custom scripts and test side effects can be opaque in the transcript. Passing tests do not prove a correct patch.
- **Cache rewrite estimate.** Compare consecutive responses with recorded billed usage. With a prior cache hit, a rewrite qualifies if the next response writes at least 80 percent of the prior input context and reads at most 20 percent of the prior cache-read count. Estimate rewritten tokens as the smaller of recorded cache writes and the prior context minus the current reads. A gap over five minutes is classified as `ttl_expiry`. A gap of five minutes or less is `prefix_break`. Missing or reversed timestamps yield `unknown_gap`. Apply the current model's write-minus-read price to the estimate, proportionally across recorded write tiers when both appear. These events are diagnostic classifications, and their estimates are already part of listed token cost.
- **Pricing.** Each billed response uses its recorded model ID and standard global Anthropic API list prices. Recorded one-hour writes use the one-hour rate. Other writes use the five-minute rate. Model-aware context tiers are applied where listed. Estimates cover standard usage under the table dated 2026-11-29. [Anthropic pricing](https://platform.claude.com/docs/en/about-claude/pricing)

## JSON schema version 1

All fields are present. Array fields are empty when they have no elements. Integers are nonnegative. A line is a one-based physical JSONL line, including skipped and blank lines. Fractions are numbers in [0, 1] or null where specified. Money values are estimated USD numbers, or null if any billed usage in the referenced scope has a missing or unpriced model. An empty cost scope is zero.

| Top-level field | Type and meaning |
| --- | --- |
| `schema_version` | Integer, currently 1 |
| `pricing_as_of` | ISO date of the pricing table |
| `interpretation` | Human-readable interpretation of the diagnostics |
| `summary` | Summary object described below |
| `reports` | Array of transcript report objects, in analysis order |

| Summary field | Type and meaning |
| --- | --- |
| `analysed`, `with_signal` | Integer counts of all reports and those with a signal |
| `total_tokens`, `post_signal_tokens`, `termination_lag_tokens` | Integer token counts summed across reports |
| `total_usd`, `post_signal_usd`, `termination_lag_usd` | Money totals for the corresponding token scopes |
| `mean_fraction`, `median_fraction` | Per-report post-signal fraction mean and median, or null when none are defined |
| `mean_random_cut_fraction` | Mean of the same reports' baseline fractions, or null when none are defined |

| Report field | Type and meaning |
| --- | --- |
| `path` | File path string |
| `entries`, `skipped_lines` | Integer counts of JSON object records read and malformed nonblank records skipped |
| `assistant_turns`, `tool_calls`, `tool_errors` | Integer counts of logical assistant responses, distinct valid tool calls, and matched results with `is_error: true` |
| `total_tokens`, `post_signal_tokens` | Integer counts of billed tokens and those strictly after the signal |
| `total_usd`, `post_signal_usd` | Money totals for the corresponding token counts |
| `models`, `unpriced_models` | Sorted arrays of observed model strings and unpriced billed model strings. The latter uses `(missing)` for missing IDs. |
| `signal` | Null or object with `kind` (`tool_error`, `repeat_call`, or `edit_thrash`) and integer `line` |
| `post_signal_fraction`, `random_cut_fraction` | Fractions, or null when there is no signal or no billed usage |
| `termination_lag` | Null or object with integer `pass_line`, integer `tokens`, and money `usd` |
| `cache_events` | Array in response order. Each object has integer `line`, `kind` (`prefix_break`, `ttl_expiry`, or `unknown_gap`), numeric `gap_seconds` or null, integer `rewritten_tokens`, and money `extra_usd`. |

## Python comparison

Both implementations were run on a synthetic fixture using Claude Code record shapes. These values are fixture assertions. [split-session.jsonl](testdata/split-session.jsonl)

From the Go module directory, run the following in PowerShell. Set `$env:PYTHONPATH` to `code/src` in the main checkout when running from a linked worktree without the Python source.

```powershell
$env:PYTHONPATH = '<main checkout>/code/src'
$fixture = 'internal/waste/testdata/split-session.jsonl'
python -B -m amase waste --json $fixture
go run ./cmd/amase waste --json $fixture
```

| Fixture field | Frozen Python v0.1.0 | Go |
| --- | ---: | ---: |
| Parsed records | 17 | 17 |
| Assistant records/responses | 10 | 7 |
| Tool calls | 8 | 6 |
| Billed tokens | 10,113 | 7,066 |
| First repetition signal (physical line) | 5 | 10 |
| Post-signal tokens | 7,066 | 4,026 |
| Total USD | 0.00917 | 0.00888 |
| Post-signal USD | 0.00756 | 0.00339 |

The Python command counts each split row independently. This produces a repetition warning before any matching result. Go counts distinct calls and reaches that warning after three matching results. Go records zero tool errors from the fixture's ordinary source text, which the Python parser marks as errors. Python reports the physical cut as a zero-based index.

Go replaces read-count and edit-count warnings with exact request/result loops and single-file edit/test-failure cycles. It uses the first matched result for each tool ID and cuts on a one-based result line. It adds the random-cut baseline, termination-lag and cache rewrite diagnostics, and replaces the GAIA comparison with language describing the scope of the transcript measurements. The versioned JSON uses a structured signal with kind and location and omits excerpts of tool input or output. It reports malformed lines, model coverage, and tool errors and keeps full numeric precision. The summary counts any detected signal in `with_signal` and uses positive-token reports for the fraction statistics. The terminal output covers each analysed file and includes text for missing diagnostics. The recorded model sets pricing in USD and replaces the model override and INR conversion. Discovery deduplicates repeated paths and rejects missing explicit inputs. Threshold and limit validation reject values outside their accepted ranges.
