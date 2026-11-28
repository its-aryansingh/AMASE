import assert from 'node:assert/strict'
import { test } from 'node:test'
import { parseWireEvent } from './events.ts'
import { eventJSON } from './test-events.ts'

test('rejects malformed envelopes and unknown event types', () => {
  for (const raw of ['{', 'null', '[]', '{}', eventJSON(1, 'Compacted', {}), eventJSON(1, '__proto__', {})]) {
    assert.equal(parseWireEvent(raw), null)
  }
  const raw = eventJSON(1, 'AssistantText', { text: 'hello' })
  for (const missing of ['seq', 'hash', 'type', 'ts', 'data']) {
    const event: Record<string, unknown> = JSON.parse(raw)
    delete event[missing]
    assert.equal(parseWireEvent(JSON.stringify(event)), null, 'reject absent ' + missing)
  }
  assert.equal(parseWireEvent(raw.replace('2026-11-29T10:00:00.123456789Z', 'last week')), null)
  assert.equal(parseWireEvent(eventJSON(0, 'AssistantText', { text: 'hello' })), null)
})

test('checks required fields and the shapes of known payloads', () => {
  for (const [type, data] of [
    ['AssistantText', {}], ['TurnCompleted', { status: 'ok', duration_ms: 2.3 }],
    ['ApprovalRequested', { approval_id: 'a', call_id: 'c', tool: 'go', deadline: 10 }],
    ['ToolRequested', { call_id: 'c', tool: 'Read', action: { category: 'read' } }],
    ['PolicyDecided', { call_id: 'c', source: 'codex_rpc', verdict: 'allow', rules: [2], decided_in_ns: 0 }],
    ['CriticReport', {}],
  ] as const) {
    assert.equal(parseWireEvent(eventJSON(1, type, data)), null, type)
  }
})

test('accepts optional Go fields, clipped CAVA, and raw message values', () => {
  assert.equal(parseWireEvent(eventJSON(1, 'PolicyDecided', {
    call_id: '', verdict: 'allow', source: 'pretooluse_hook', decided_in_ns: 0, next_field: 'allowed on the wire',
  }, {}))?.type, 'PolicyDecided')

  const base = { call_id: 'c', tool: 'Read', input: { path: 'calc.go' } }
  for (const action of [
    null,
    { operation: 'fs.read', category: 'read' },
    { bytes: 90000, sha256: 'a'.repeat(64), prefix: '{"schema_version":1' },
    { schema_version: 1, runtime: 'claude-code', operation: 'fs.read', category: 'read', systems_touched: ['fs'], reversible: true, target: ['calc.go'] },
  ]) {
    const event = parseWireEvent(eventJSON(2, 'ToolRequested', { ...base, action }))
    assert.equal(event?.type, 'ToolRequested')
    assert.deepEqual(event.data.action, action)
  }

  assert.equal(parseWireEvent(eventJSON(3, 'CriticReport', { findings: null }))?.type, 'CriticReport')
})
