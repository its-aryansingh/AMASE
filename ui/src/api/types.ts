export type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue }
export type Harness = 'claude' | 'codex' | 'acp'

export interface HarnessInfo {
  id: string
  agent?: string
  label: string
  available: boolean
  version?: string
  reason?: string
}

export interface IssueRef { url: string; repo: string; number: number; title: string }
export interface Issue extends IssueRef { body: string }

export interface HarnessSelection { harness: string; agent?: string; model?: string }
export interface CompareRequest {
  repo: string
  prompt: string
  harnesses: HarnessSelection[]
  issue?: IssueRef
  base_ref?: string
  max_usd?: number
}
export interface CompareTaskResult {
  harness: string
  agent?: string
  task_id?: string
  error?: { code: string; message: string }
}
export interface CompareResult { group: string; tasks: CompareTaskResult[] }

export interface Action {
  schema_version: number
  runtime: string
  executable?: string
  operation: string
  category: string
  systems_touched: string[] | null
  reversible: boolean
  target: string[] | null
}

export type ObservedAction = Pick<Action, 'operation' | 'category'> & Partial<Omit<Action, 'operation' | 'category'>>

export interface ClippedJSON {
  bytes: number
  sha256: string
  prefix: string
}

export interface DaemonStartedData {
  version: string
  pid: number
  prev_shutdown: string
  torn_tail_bytes?: number
  interrupted_turns?: number
  expired_approvals?: number
  possible_receipt_gap?: boolean
}

export interface DaemonStoppedData { reason: string }
export interface RepoRegisteredData { repo_id: string; path: string }

export interface TaskCreatedData {
  group?: string
  issue?: IssueRef
  task_id: string
  repo_id: string
  harness: string
  agent?: string
  base_ref: string
  prompt: string
}

export interface WorktreeData { path: string; branch: string }

export interface SessionStartedData {
  provider_id: string
  harness_version?: string
  model?: string
}

export interface SessionEndedData { reason: string }
export interface TurnStartedData { prompt: string }
export interface AssistantTextData { text: string }

export interface ToolRequestedData {
  call_id: string
  tool: string
  input?: JsonValue
  action?: ObservedAction | ClippedJSON | null
  fingerprint?: string
}

export interface PolicyDecidedData {
  call_id: string
  verdict: string
  rules?: string[]
  reason?: string
  fingerprint?: string
  source: string
  decided_in_ns: number
}

export interface ApprovalRequestedData {
  approval_id: string
  call_id: string
  tool: string
  command?: string
  rules?: string[]
  reason?: string
  deadline: string
}

export interface ApprovalResolvedData {
  approval_id: string
  call_id: string
  decision: string
  by: string
  reason?: string
}

export interface ApprovalExpiredData { approval_id: string; call_id: string; reason: string }

export interface ToolCompletedData {
  call_id: string
  is_error: boolean
  exit_code?: number
  output_bytes: number
  output_sha256?: string
  output_prefix?: string
}

export interface UsageReportedData {
  message_id: string
  model?: string
  input: number
  output: number
  cache_read: number
  cache_write: number
}

export interface CheckpointSavedData { phase: string; ref: string; commit: string; tree: string }

export interface RewindPerformedData {
  to_ref: string
  undo_ref: string
  restored?: string[]
  removed?: string[]
}

export interface GovernorSignalData {
  kind: string
  steps?: number
  tokens?: number
  detail?: string
  mode: string
}

export interface PinInjectedData { bundle_sha256: string; tokens_est: number }
export interface AttritionDetectedData { call_id: string; kind: string }
export interface CriticReportData { findings: JsonValue }

export interface TurnCompletedData {
  status: string
  stop_reason?: string
  duration_ms?: number
  cost_usd?: number
}

export interface TurnInterruptedData { reason: string }
export interface QueueDroppedData { queue: string; count: number }

export interface EventData {
  DaemonStarted: DaemonStartedData
  DaemonStopped: DaemonStoppedData
  RepoRegistered: RepoRegisteredData
  TaskCreated: TaskCreatedData
  WorktreeCreated: WorktreeData
  WorktreeRemoved: WorktreeData
  SessionStarted: SessionStartedData
  SessionEnded: SessionEndedData
  TurnStarted: TurnStartedData
  AssistantText: AssistantTextData
  ToolRequested: ToolRequestedData
  PolicyDecided: PolicyDecidedData
  ApprovalRequested: ApprovalRequestedData
  ApprovalResolved: ApprovalResolvedData
  ApprovalExpired: ApprovalExpiredData
  ToolCompleted: ToolCompletedData
  UsageReported: UsageReportedData
  CheckpointSaved: CheckpointSavedData
  RewindPerformed: RewindPerformedData
  GovernorSignal: GovernorSignalData
  PinInjected: PinInjectedData
  AttritionDetected: AttritionDetectedData
  CriticReport: CriticReportData
  TurnCompleted: TurnCompletedData
  TurnInterrupted: TurnInterruptedData
  QueueDropped: QueueDroppedData
}

export interface Envelope<Type extends string = string, Data = JsonValue> {
  type: Type
  repo?: string
  task?: string
  session?: string
  turn?: number
  data: Data
}

export interface WireEvent<Type extends string = string, Data = JsonValue> extends Envelope<Type, Data> {
  seq: number
  ts: string
  hash: string
}

export type EventType = keyof EventData
export type EventEnvelope = { [Type in EventType]: Envelope<Type, EventData[Type]> }[EventType]
export type AmaseEvent = { [Type in EventType]: WireEvent<Type, EventData[Type]> }[EventType]

export interface Daemon {
  started_seq: number
  version: string
  prev_shutdown: string
  running: boolean
}

export interface Usage {
  input: number
  output: number
  cache_read: number
  cache_write: number
  cost_usd: number
}

export interface Turn {
  n: number
  session: string
  status: string
  prompt: string
  stop_reason?: string
  cost_usd?: number
  checkpoints?: Record<string, string>
}

export interface Task {
  group?: string
  issue?: IssueRef
  id: string
  repo_id: string
  harness: string
  agent?: string
  base_ref: string
  prompt: string
  worktree?: string
  branch?: string
  session?: string
  provider_id?: string
  model?: string
  removed?: boolean
  turns: Turn[] | null
  usage: Usage
  signals: number
}

export interface Approval {
  id: string
  call_id: string
  task: string
  session: string
  turn: number
  tool: string
  command?: string
  rules?: string[]
  reason?: string
  deadline: string
  state: string
  by?: string
}

export interface State {
  last_seq: number
  daemon: Daemon
  repos: Record<string, string>
  tasks: Record<string, Task>
  approvals: Record<string, Approval>
  usage: Usage
}
