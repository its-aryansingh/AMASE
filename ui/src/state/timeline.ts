import type { AmaseEvent } from '../api/types.ts'
import { put } from './model.ts'
import type { AppState, TimelineItem, ToolCall } from './model.ts'

export function addTimelineItem(state: AppState, task: string | undefined, item: TimelineItem): AppState {
  if (!task) return state
  return { ...state, timelines: put(state.timelines, task, [...state.timelines.get(task) ?? [], item]) }
}

export function replaceTurnCompletion(
  state: AppState, task: string, event: Extract<AmaseEvent, { type: 'TurnCompleted' }>, previousSeq?: number,
): AppState {
  const item: TimelineItem = { kind: 'event', event }
  const items = state.timelines.get(task)
  const index = previousSeq === undefined ? -1 : items?.findIndex(
    (entry) => entry.kind === 'event' && entry.event.seq === previousSeq,
  ) ?? -1
  return items && index >= 0
    ? { ...state, timelines: put(state.timelines, task, items.with(index, item)) }
    : addTimelineItem(state, task, item)
}

type ToolEvent = Extract<AmaseEvent, { type:
  | 'ToolRequested' | 'PolicyDecided' | 'ApprovalRequested' | 'ToolCompleted' | 'AttritionDetected'
}>

export function joinToolCall(state: AppState, event: ToolEvent): AppState {
  const callId = event.data.call_id
  // No stable pair exists for an empty call ID or an unstamped session.
  const key = event.session && callId ? JSON.stringify([event.session, callId]) : String(event.seq)
  const existing = state.tools.get(key)
  const tool: ToolCall = { ...existing ?? { key, callId, decisions: [], approvalIds: [], attrition: [], ungated: false } }
  switch (event.type) {
    case 'ToolRequested': tool.request = event.data; break
    case 'PolicyDecided': tool.decisions = [...tool.decisions, event.data]; break
    case 'ApprovalRequested': tool.approvalIds = [...tool.approvalIds, event.data.approval_id]; break
    case 'ToolCompleted': tool.result = event.data; break
    case 'AttritionDetected': tool.attrition = [...tool.attrition, event.data]; break
  }
  tool.ungated = tool.request !== undefined && tool.decisions.length === 0
  const next = { ...state, tools: put(state.tools, key, tool) }
  return existing ? next : addTimelineItem(next, event.task, {
    kind: 'tool', key, seq: event.seq, session: event.session, turn: event.turn,
  })
}
