import { boolean, int, nullable, optional, parsedJSON, positive, sha256, shape, string, strings, timestamp, unsigned, number } from './guards.ts'
import type { Guard } from './guards.ts'
import { isIssueRef } from './issue.ts'
import type { AmaseEvent, ClippedJSON, EventData, EventType, ObservedAction, WireEvent } from './types.ts'

const cava = shape<ObservedAction>({
  schema_version: optional(int), runtime: optional(string), executable: optional(string), operation: string,
  category: string, systems_touched: optional(nullable(strings)), reversible: optional(boolean), target: optional(nullable(strings)),
})
const clipped = shape<ClippedJSON>({ bytes: unsigned, sha256, prefix: string })
const action: Guard<ObservedAction | ClippedJSON> = (value) => cava(value) || clipped(value)

const payload: { [Type in EventType]: Guard<EventData[Type]> } = {
  DaemonStarted: shape({
    version: string, pid: int, prev_shutdown: string, torn_tail_bytes: optional(unsigned),
    interrupted_turns: optional(unsigned), expired_approvals: optional(unsigned), possible_receipt_gap: optional(boolean),
  }),
  DaemonStopped: shape({ reason: string }),
  RepoRegistered: shape({ repo_id: string, path: string }),
  TaskCreated: shape({ task_id: string, repo_id: string, harness: string, agent: optional(string), base_ref: string, prompt: string, group: optional(string), issue: optional(isIssueRef) }),
  WorktreeCreated: shape({ path: string, branch: string }),
  WorktreeRemoved: shape({ path: string, branch: string }),
  SessionStarted: shape({ provider_id: string, harness_version: optional(string), model: optional(string) }),
  SessionEnded: shape({ reason: string }),
  TurnStarted: shape({ prompt: string }),
  AssistantText: shape({ text: string }),
  ToolRequested: shape({
    call_id: string, tool: string, input: optional(parsedJSON), action: optional(nullable(action)), fingerprint: optional(string),
  }),
  PolicyDecided: shape({
    call_id: string, verdict: string, rules: optional(strings), reason: optional(string),
    fingerprint: optional(string), source: string, decided_in_ns: unsigned,
  }),
  ApprovalRequested: shape({
    approval_id: string, call_id: string, tool: string, command: optional(string),
    rules: optional(strings), reason: optional(string), deadline: timestamp,
  }),
  ApprovalResolved: shape({ approval_id: string, call_id: string, decision: string, by: string, reason: optional(string) }),
  ApprovalExpired: shape({ approval_id: string, call_id: string, reason: string }),
  ToolCompleted: shape({
    call_id: string, is_error: boolean, exit_code: optional(int), output_bytes: unsigned,
    output_sha256: optional(string), output_prefix: optional(string),
  }),
  UsageReported: shape({ message_id: string, model: optional(string), input: unsigned, output: unsigned, cache_read: unsigned, cache_write: unsigned }),
  CheckpointSaved: shape({ phase: string, ref: string, commit: string, tree: string }),
  RewindPerformed: shape({ to_ref: string, undo_ref: string, restored: optional(strings), removed: optional(strings) }),
  GovernorSignal: shape({ kind: string, steps: optional(unsigned), tokens: optional(unsigned), detail: optional(string), mode: string }),
  PinInjected: shape({ bundle_sha256: string, tokens_est: unsigned }),
  AttritionDetected: shape({ call_id: string, kind: string }),
  CriticReport: shape({ findings: parsedJSON }),
  TurnCompleted: shape({ status: string, stop_reason: optional(string), duration_ms: optional(unsigned), cost_usd: optional(number) }),
  TurnInterrupted: shape({ reason: string }),
  QueueDropped: shape({ queue: string, count: unsigned }),
}

const wire = shape<WireEvent<string, unknown>>({
  type: string, repo: optional(string), task: optional(string), session: optional(string),
  turn: optional(unsigned), data: (value): value is unknown => value !== undefined,
  seq: positive, ts: timestamp, hash: sha256,
})

function isEventType(type: string): type is EventType {
  return Object.hasOwn(payload, type)
}

function isAmaseEvent(value: unknown): value is AmaseEvent {
  return wire(value) && isEventType(value.type) && payload[value.type](value.data)
}

export function parseWireEvent(json: string): AmaseEvent | null {
  try {
    const value: unknown = JSON.parse(json)
    return isAmaseEvent(value) ? value : null
  } catch {
    return null
  }
}
