import type { Usage } from '../api/types.ts'
import type { AppState, ProjectedTask } from './model.ts'

export type TaskChip = 'Needs approval' | 'Working' | 'Signal' | 'Error' | 'Interrupted' | 'Green' | 'Idle'

export function eligibleRepos(state: AppState): ReadonlyMap<string, string> {
  // The snapshot supplies historical labels before replay reaches the current boot.
  return state.lastSeq < state.daemon.started_seq ? state.repos : state.bootRepos
}

export function taskChip(state: AppState, task: ProjectedTask): TaskChip {
  for (const approval of state.approvals.values()) {
    if (approval.task === task.id && approval.state === 'pending') return 'Needs approval'
  }

  const turn = task.turns.at(-1)
  if (!turn) return 'Idle'
  if (turn.status === 'running') return 'Working'
  if (turn.signal) return 'Signal'
  if (turn.status === 'error') return 'Error'
  if (turn.status === 'interrupted') return 'Interrupted'
  return turn.status === 'ok' ? 'Green' : 'Idle'
}

type InputUsage = Pick<Usage, 'cache_read' | 'cache_write' | 'input'>

export function totalInputTokens(usage: InputUsage): number {
  return usage.input + usage.cache_read + usage.cache_write
}

export function cacheHitPercent(usage: InputUsage): number {
  const total = totalInputTokens(usage)
  return total === 0 ? 0 : (usage.cache_read / total) * 100
}

export function shadowPrice(usage: Pick<Usage, 'cost_usd'>): number {
  return usage.cost_usd
}

export function pendingApprovals(state: Pick<AppState, 'approvals'>) {
  return [...state.approvals.values()]
    .filter((approval) => approval.state === 'pending')
    .sort((a, b) => Date.parse(a.deadline) - Date.parse(b.deadline) || a.id.localeCompare(b.id))
}
