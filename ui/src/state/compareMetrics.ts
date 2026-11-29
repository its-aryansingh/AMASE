import { isTestCommand } from '../lib/compareCommand.ts'
import type { DiffFile } from '../lib/diff.ts'
import type { AppState, ProjectedTask } from './model.ts'
import { cacheHitPercent, taskChip, totalInputTokens } from './selectors.ts'
import { turnKey } from './timeline.ts'

export type ChangedFile = { path: string; added: number; removed: number }

export function unionChangedFiles(diffs: readonly (readonly DiffFile[])[]) {
  const files = new Map<string, ChangedFile>()
  let added = 0
  let removed = 0
  for (const diff of diffs) {
    for (const file of diff) {
      const path = file.newPath ?? file.oldPath
      if (!path) continue
      const previous = files.get(path)
      added += file.additions
      removed += file.deletions
      files.set(path, { path, added: (previous?.added ?? 0) + file.additions, removed: (previous?.removed ?? 0) + file.deletions })
    }
  }
  return { changed: files.size, added, removed, entries: [...files.values()].sort((a, b) => a.path.localeCompare(b.path)) }
}

function commandText(value: unknown): string | undefined {
  if (typeof value === 'string') return value
  if (Array.isArray(value) && value.every((part) => typeof part === 'string')) return value.join(' ')
}

export function compareMetrics(task: ProjectedTask, state: AppState, now: number) {
  const tools = { requested: 0, allowed: 0, denied: 0, human: 0, ungated: 0 }
  const starts = new Map<string, number>()
  const ends = new Map<string, number>()
  let lastTest: { command: string; exitCode?: number; isError: boolean; seq: number } | undefined
  let assistant = ''
  for (const item of state.timelines.get(task.id) ?? []) {
    if (item.kind === 'event') {
      const { event } = item
      const key = turnKey(event.session, event.turn)
      if (event.type === 'TurnStarted') starts.set(key, Date.parse(event.ts))
      if (event.type === 'TurnCompleted' || event.type === 'TurnInterrupted') ends.set(key, Date.parse(event.ts))
      if (event.type === 'AssistantText' && event.data.text.trim()) assistant = event.data.text
      continue
    }
    const tool = state.tools.get(item.key)
    if (!tool) continue
    if (tool.request) tools.requested++
    const approvals = tool.approvalIds.map((id) => state.approvals.get(id))
    const resolved = approvals.findLast((approval) => approval?.state === 'approved' || approval?.state === 'denied' || approval?.state === 'timed_out')
    const verdict = tool.decisions.at(-1)?.verdict
    if (resolved?.state === 'approved' && resolved.by === 'human') tools.human++
    if (resolved?.state === 'approved' || (!resolved && verdict === 'allow')) tools.allowed++
    if (resolved?.state === 'denied' || resolved?.state === 'timed_out' || (!resolved && verdict === 'deny')) tools.denied++
    if (tool.ungated && approvals.length === 0) tools.ungated++

    const input = tool.request?.input
    const command = input && typeof input === 'object' && !Array.isArray(input)
      ? commandText(input.command) ?? commandText(input.cmd)
      : commandText(input)
    const knownCommand = approvals.findLast((approval) => approval?.command)?.command ?? command
    const seq = tool.resultSeq ?? item.seq
    if (knownCommand && tool.result && isTestCommand(knownCommand) && seq > (lastTest?.seq ?? -1)) {
      const { exit_code: exitCode, is_error: isError } = tool.result
      lastTest = { command: knownCommand, exitCode, isError: exitCode === undefined ? isError : exitCode !== 0, seq }
    }
  }
  let durationMs = 0
  for (const turn of task.turns) {
    const key = turnKey(turn.session, turn.n)
    const start = starts.get(key)
    const end = turn.status === 'running' ? now : ends.get(key)
    const elapsed = start !== undefined && end !== undefined ? Math.max(0, end - start) : 0
    durationMs += turn.status === 'running' ? elapsed : (turn.duration_ms ?? elapsed)
  }
  const pending = [...state.approvals.values()].find((approval) => approval.task === task.id && approval.state === 'pending')
  const last = task.turns.at(-1)
  const chip = taskChip(state, task)
  const status = chip === 'Needs approval' ? chip
    : last?.status === 'error' ? 'Error'
    : last?.status === 'interrupted' ? 'Interrupted'
    : last?.status === 'ok' ? 'Done' : chip
  const { usage } = task
  return {
    status, turns: task.turns.length, durationMs, tools, assistant, pending, running: last?.status === 'running',
    finished: last?.status === 'ok' || last?.status === 'error',
    tokens: { input: totalInputTokens(usage), output: usage.output, cacheHitPct: cacheHitPercent(usage) },
    shadowUsd: task.turns.some((turn) => (turn.cost_usd ?? 0) > 0) ? usage.cost_usd : undefined,
    lastTest,
  }
}

export type CompareMetrics = ReturnType<typeof compareMetrics>
export type ValueMarker = 'lowest cost' | 'fewest steps' | 'exit 0'
export function bestValue(metrics: ReadonlyMap<string, CompareMetrics>) {
  const finished = [...metrics].filter(([, data]) => data.finished)
  const markers = new Map<string, ValueMarker[]>()
  if (finished.length < 2) return markers
  const reportedCosts = finished.flatMap(([, data]) => data.shadowUsd === undefined ? [] : [data.shadowUsd])
  const cost = reportedCosts.length >= 2 ? Math.min(...reportedCosts) : undefined
  const steps = Math.min(...finished.map(([, data]) => data.tools.requested))
  for (const [id, data] of finished) {
    const labels: ValueMarker[] = []
    if (cost !== undefined && data.shadowUsd === cost) labels.push('lowest cost')
    if (data.tools.requested === steps) labels.push('fewest steps')
    if (data.lastTest?.exitCode === 0) labels.push('exit 0')
    markers.set(id, labels)
  }
  return markers
}
