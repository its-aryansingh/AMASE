import type { AmaseEvent, Envelope, Usage, UsageReportedData } from '../api/types.ts'
import type { FeedUpdate } from '../api/feed.ts'
import { emptyUsage, put } from './model.ts'
import type { AppState, ProjectedTask, ProjectedTurn, TimelineEvent, ToolCall } from './model.ts'
import { addTimelineItem, joinToolCall, replaceTurnCompletion } from './timeline.ts'
import type { ToolWriter } from './timeline.ts'

export { initialState } from './model.ts'
export type { AppState, Connection, ProjectedApproval, ProjectedTask, ProjectedTurn, TimelineItem, ToolCall } from './model.ts'

type TaskAction = (task: ProjectedTask) => ProjectedTask

function updateTask(state: AppState, id: string | undefined, update: TaskAction): AppState {
  const task = id && state.tasks.get(id)
  return id && task ? { ...state, tasks: put(state.tasks, id, update(task)) } : state
}

function turnIndex(task: ProjectedTask, event: Envelope<string, unknown>): number {
  return task.turns.findLastIndex((turn) => turn.n === event.turn && (!event.session || turn.session === event.session))
}

function updateTurn(task: ProjectedTask, event: Envelope<string, unknown>, change: Partial<ProjectedTurn>): ProjectedTask {
  const index = turnIndex(task, event)
  const turn = task.turns[index]
  return turn ? { ...task, turns: task.turns.with(index, { ...turn, ...change }) } : task
}

function addUsage(usage: Usage, data: UsageReportedData): Usage {
  return {
    input: usage.input + data.input,
    output: usage.output + data.output,
    cache_read: usage.cache_read + data.cache_read,
    cache_write: usage.cache_write + data.cache_write,
    cost_usd: usage.cost_usd,
  }
}

function addCost(usage: Usage, cost: number): Usage {
  return { ...usage, cost_usd: usage.cost_usd + cost }
}

function settleHookCompletions(tasks: AppState['tasks']): AppState['tasks'] {
  const recovered = new Map(tasks)
  for (const [id, task] of tasks) {
    if (task.turns.some((turn) => turn.status === 'running' && turn.hookStatus)) {
      recovered.set(id, { ...task, turns: task.turns.map((turn) =>
        turn.status === 'running' && turn.hookStatus ? { ...turn, status: turn.hookStatus } : turn) })
    }
  }
  return recovered
}

export function project(previous: AppState, event: AmaseEvent): AppState {
  return applyEvent(previous, event, put)
}

export function projectFrame(previous: AppState, updates: readonly FeedUpdate[]): AppState {
  let tools: Map<string, ToolCall> | undefined
  const writeTool: ToolWriter = (map, key, value) => {
    if (!tools) tools = new Map(map)
    return tools.set(key, value)
  }
  let state = previous
  for (const update of updates) {
    state = update.kind === 'event'
      ? applyEvent(state, update.event, writeTool)
      : { ...state, connection: update.connection }
  }
  return state
}

function applyEvent(previous: AppState, event: AmaseEvent, writeTool: ToolWriter): AppState {
  if (event.seq <= previous.lastSeq) return previous
  const state: AppState = {
    ...previous, lastSeq: event.seq, lastEventAt: event.ts, ledger: { seq: event.seq, tip: event.hash },
    lastCompletionSeq: event.type === 'TurnCompleted' ? event.seq : previous.lastCompletionSeq,
  }
  const task = state.tasks.get(event.task ?? '')
  const withTimeline = (next: AppState, item: TimelineEvent) =>
    addTimelineItem(next, event.task, { kind: 'event', event: item })

  switch (event.type) {
    case 'DaemonStarted': {
      const receiptGap = event.data.prev_shutdown === 'clean'
        ? Boolean(event.data.possible_receipt_gap)
        : (previous.receiptGap || Boolean(event.data.possible_receipt_gap))
      return {
        ...state,
        tasks: event.data.prev_shutdown === 'unclean' ? settleHookCompletions(state.tasks) : state.tasks,
        daemon: { started_seq: event.seq, version: event.data.version, prev_shutdown: event.data.prev_shutdown, running: true },
        bootRepos: new Map(),
        recovery: event.data.prev_shutdown === 'unclean' ? event.data : undefined,
        receiptGap,
      }
    }
    case 'DaemonStopped':
      return { ...state, daemon: { ...state.daemon, running: false } }
    case 'RepoRegistered': {
      const { repo_id: id, path } = event.data
      return { ...state, repos: put(state.repos, id, path), bootRepos: put(state.bootRepos, id, path) }
    }
    case 'TaskCreated': {
      const { task_id: id, repo_id, harness, agent, base_ref, prompt, group, issue } = event.data
      const created: ProjectedTask = { id, repo_id, harness, agent, base_ref, prompt, group, issue, createdAt: event.ts, turns: [], usage: emptyUsage(), signals: 0 }
      return { ...state, tasks: put(state.tasks, id, created) }
    }
    case 'WorktreeCreated':
      return updateTask(state, event.task, (current) => ({ ...current, worktree: event.data.path, branch: event.data.branch }))
    case 'WorktreeRemoved':
      return updateTask(state, event.task, (current) => ({ ...current, removed: true }))
    case 'SessionStarted':
      return updateTask(state, event.task, (current) => ({
        ...current, session: event.session, provider_id: event.data.provider_id, model: event.data.model, sessionEnded: undefined,
      }))
    case 'SessionEnded':
      return withTimeline(updateTask(state, event.task, (current) => ({ ...current, sessionEnded: event.data.reason })), event)
    case 'TurnStarted':
      if (task && turnIndex(task, event) !== -1) return state
      return withTimeline(updateTask(state, event.task, (current) => ({
        ...current,
        turns: [...current.turns, { n: event.turn ?? 0, session: event.session ?? '', status: 'running', prompt: event.data.prompt, signal: false }],
      })), event)
    case 'TurnCompleted': {
      if (!task || !event.task) return state
      const turn = task.turns[turnIndex(task, event)]
      if (!turn) return state
      const { status, stop_reason, cost_usd, duration_ms } = event.data
      if (stop_reason === 'stop_hook') {
        // Claude's result follows its Stop hook. A post checkpoint can
        // release the running state while the final result is in flight.
        if (turn.completionSeq !== undefined) return state
        return updateTask(state, event.task, (current) => updateTurn(current, event, {
          hookStatus: status,
          status: turn.checkpoints?.post && turn.status === 'running' ? status : turn.status,
        }))
      }

      const costDelta = cost_usd === undefined ? 0 : cost_usd - (turn.cost_usd ?? 0)
      const next = updateTurn(task, event, {
        status: status || turn.status, stop_reason: stop_reason || turn.stop_reason,
        cost_usd: cost_usd ?? turn.cost_usd, duration_ms: duration_ms ?? turn.duration_ms,
        completionSeq: event.seq,
      })
      return replaceTurnCompletion({
        ...state,
        tasks: put(state.tasks, event.task, { ...next, usage: addCost(task.usage, costDelta) }),
        usage: addCost(state.usage, costDelta),
      }, event.task, event, turn.completionSeq)
    }
    case 'TurnInterrupted':
      return withTimeline(updateTask(state, event.task, (current) => updateTurn(current, event, {
        status: 'interrupted', stop_reason: event.data.reason,
      })), event)
    case 'CheckpointSaved':
      return withTimeline(updateTask(state, event.task, (current) => {
        const turn = current.turns[turnIndex(current, event)]
        if (!turn) return current
        const status = event.data.phase === 'post' && turn.status === 'running' && turn.hookStatus
          ? turn.hookStatus : turn.status
        return updateTurn(current, event, { status, checkpoints: { ...turn.checkpoints, [event.data.phase]: event.data.commit } })
      }), event)
    case 'UsageReported': {
      const next = { ...state, usage: addUsage(state.usage, event.data) }
      return updateTask(next, event.task, (current) => ({
        ...current, model: current.model || event.data.model || undefined, usage: addUsage(current.usage, event.data),
      }))
    }
    case 'GovernorSignal':
      return withTimeline(updateTask({ ...state, signalCount: state.signalCount + 1 }, event.task, (current) => ({
        ...updateTurn(current, event, { signal: true }), signals: current.signals + 1,
      })), event)
    case 'ApprovalRequested': {
      const { approval_id: id, ...data } = event.data
      const next = joinToolCall({
        ...state,
        approvals: put(state.approvals, id, {
          ...data, id, task: event.task ?? '', session: event.session ?? '', turn: event.turn ?? 0,
          state: 'pending', requestedAt: event.ts,
        }),
      }, event, writeTool)
      return withTimeline(next, event)
    }
    case 'ApprovalResolved':
    case 'ApprovalExpired': {
      const approval = state.approvals.get(event.data.approval_id)
      if (!approval) return state
      const resolution = event.type === 'ApprovalExpired'
        ? { state: 'expired' }
        : { by: event.data.by, state: event.data.by === 'timeout' ? 'timed_out' : event.data.decision === 'allow' ? 'approved' : 'denied' }
      return {
        ...state, approvals: put(state.approvals, approval.id, { ...approval, ...resolution, resolutionReason: event.data.reason }),
      }
    }
    case 'ToolRequested':
    case 'PolicyDecided':
    case 'ToolCompleted':
    case 'AttritionDetected':
      return joinToolCall(state, event, writeTool)
    case 'AssistantText':
    case 'RewindPerformed':
    case 'PinInjected':
    case 'CriticReport':
      return withTimeline(state, event)
    case 'QueueDropped':
      return { ...state, dropped: put(state.dropped, event.data.queue, (state.dropped.get(event.data.queue) ?? 0) + event.data.count) }
    default: {
      const exhaustive: never = event
      return exhaustive
    }
  }
}
