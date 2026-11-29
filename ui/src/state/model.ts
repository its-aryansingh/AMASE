import type { AmaseEvent, Approval, AttritionDetectedData, Daemon, DaemonStartedData, PolicyDecidedData, Task, ToolCompletedData, ToolRequestedData, Turn, Usage } from '../api/types.ts'

export interface ProjectedTurn extends Turn {
  duration_ms?: number
  signal: boolean
  hookStatus?: string
  completionSeq?: number
}

export interface ProjectedTask extends Omit<Task, 'turns'> {
  turns: readonly ProjectedTurn[]
  createdAt?: string
  sessionEnded?: string
}

export interface ProjectedApproval extends Approval {
  requestedAt?: string
  resolutionReason?: string
}

export interface ToolCall {
  key: string
  callId: string
  request?: ToolRequestedData
  decisions: readonly PolicyDecidedData[]
  approvalIds: readonly string[]
  result?: ToolCompletedData
  resultSeq?: number
  attrition: readonly AttritionDetectedData[]
  ungated: boolean
}

export type TimelineEvent = Extract<AmaseEvent, { type:
  | 'TurnStarted' | 'AssistantText' | 'ApprovalRequested' | 'CheckpointSaved'
  | 'RewindPerformed' | 'GovernorSignal' | 'PinInjected' | 'CriticReport'
  | 'TurnCompleted' | 'TurnInterrupted' | 'SessionEnded'
}>

export type TimelineItem = {
  kind: 'tool'
  key: string
  seq: number
  session?: string
  turn?: number
} | {
  kind: 'event'
  event: TimelineEvent
}

export type Connection =
  | { status: 'connecting' }
  | { status: 'replaying'; target: number; received: number }
  | { status: 'online' }
  | { status: 'failed'; message: string; reload?: boolean }
  | { status: 'retrying'; retryAt: number; message: string }

export interface AppState {
  lastSeq: number
  lastEventAt?: string
  lastCompletionSeq?: number
  signalCount: number
  daemon: Daemon
  recovery?: DaemonStartedData
  receiptGap: boolean
  repos: ReadonlyMap<string, string>
  bootRepos: ReadonlyMap<string, string>
  tasks: ReadonlyMap<string, ProjectedTask>
  timelines: ReadonlyMap<string, readonly TimelineItem[]>
  tools: ReadonlyMap<string, ToolCall>
  approvals: ReadonlyMap<string, ProjectedApproval>
  usage: Usage
  dropped: ReadonlyMap<string, number>
  ledger: { seq: number; tip?: string }
  connection: Connection
}

export function emptyUsage(): Usage {
  return { input: 0, output: 0, cache_read: 0, cache_write: 0, cost_usd: 0 }
}

export function initialState(): AppState {
  return {
    lastSeq: 0,
    signalCount: 0,
    daemon: { started_seq: 0, version: '', prev_shutdown: '', running: false },
    receiptGap: false,
    repos: new Map(),
    bootRepos: new Map(),
    tasks: new Map(),
    timelines: new Map(),
    tools: new Map(),
    approvals: new Map(),
    usage: emptyUsage(),
    dropped: new Map(),
    ledger: { seq: 0 },
    connection: { status: 'connecting' },
  }
}

export function put<Key, Value>(map: ReadonlyMap<Key, Value>, key: Key, value: Value) {
  return new Map(map).set(key, value)
}
