import assert from 'node:assert/strict'
import { parseWireEvent } from './events.ts'
import type { AmaseEvent, Envelope, EventType, EventData } from './types.ts'

const time = '2026-11-29T10:00:00.123456789Z'
export const testScope = { repo: 'repo-a', task: 'task-a', session: 'session-a', turn: 1 }

export function eventJSON(seq: number, type: string, data: unknown, scope: Partial<Envelope> = testScope) {
  return JSON.stringify({ seq, ts: time, hash: seq.toString(16).padStart(64, '0'), ...scope, type, data })
}

export function testEvent<T extends EventType>(seq: number, type: T, data: EventData[T], scope?: Partial<Envelope>): AmaseEvent {
  const result = parseWireEvent(eventJSON(seq, type, data, scope))
  assert.ok(result, 'fixture must be valid for ' + type)
  return result
}
