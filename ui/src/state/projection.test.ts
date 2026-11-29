import assert from 'node:assert/strict'
import { test } from 'node:test'
import type { EventData, EventType } from '../api/types.ts'
import { testEvent, testScope } from '../api/test-events.ts'
import { initialState, project } from './projection.ts'
import type { AppState } from './model.ts'
import { groupTimelineByTurn, turnKey } from './timeline.ts'

const task = { task_id: testScope.task, repo_id: testScope.repo, harness: 'claude', base_ref: 'HEAD', prompt: 'Fix calc' }
const deadline = '2026-11-29T10:02:00Z'
const pending = { approval_id: 'a1', call_id: 'c1', deadline, tool: 'Read' }
const policy = { call_id: 'c1', source: 'pretooluse_hook', verdict: 'allow', decided_in_ns: 18400 }
const fixtures = {
  DaemonStarted: { version: '0.1.0', pid: 100, prev_shutdown: 'unclean', possible_receipt_gap: true },
  RepoRegistered: { repo_id: testScope.repo, path: '/workspace/demo' },
  TaskCreated: task,
  WorktreeCreated: { path: '/workspace/demo-calc', branch: 'amase/calc' },
  SessionStarted: { model: 'haiku', provider_id: 'claude-1' },
  TurnStarted: { prompt: 'Fix calc' },
  CheckpointSaved: { phase: 'pre', commit: 'c1', tree: 't1', ref: 'refs/amase/pre/1' },
  AssistantText: { text: 'Checking the test.' },
  ToolRequested: { call_id: 'c1', tool: 'Read' },
  PolicyDecided: policy,
  ApprovalRequested: pending,
  ApprovalResolved: { approval_id: 'a1', call_id: 'c1', decision: 'allow', by: 'human' },
  ApprovalExpired: { approval_id: 'a1', call_id: 'c1', reason: 'daemon_restart' },
  ToolCompleted: { call_id: 'c1', is_error: false, output_bytes: 12 },
  UsageReported: { message_id: 'm1', input: 42, output: 3, cache_read: 4, cache_write: 5 },
  GovernorSignal: { kind: 'termination_lag', steps: 3, mode: 'shadow' },
  PinInjected: { bundle_sha256: 'px', tokens_est: 7 },
  AttritionDetected: { call_id: 'c1', kind: 'truncated_json' },
  CriticReport: { findings: ['one'] },
  TurnInterrupted: { reason: 'interrupted' },
  TurnCompleted: { status: 'ok', stop_reason: 'end_turn', duration_ms: 1200, cost_usd: 0.012 },
  RewindPerformed: { to_ref: 'refs/amase/pre/1', undo_ref: 'refs/amase/undo/1', restored: ['calc.go'] },
  SessionEnded: { reason: 'closed' },
  WorktreeRemoved: { path: '/workspace/demo-calc', branch: 'amase/calc' },
  QueueDropped: { queue: 'low', count: 4 },
  DaemonStopped: { reason: 'shutdown' },
} satisfies { [Type in EventType]: EventData[Type] }

test('projects the full journal catalogue and preserves prior snapshots', () => {
  const entries = Object.entries(fixtures) as [EventType, EventData[EventType]][]
  assert.equal(entries.length, 26)
  const start = initialState()
  const state = entries.reduce((previous, [type, data], index) => {
    const next = project(previous, testEvent(index + 1, type, data))
    assert.equal(next.lastSeq, index + 1, type)
    return next
  }, start)
  const result = state.tasks.get(testScope.task)
  assert.equal(state.daemon.running, false)
  assert.equal(state.recovery?.possible_receipt_gap, true)
  assert.equal(state.repos.get(testScope.repo), '/workspace/demo')
  assert.equal(state.ledger.seq, 26)
  assert.equal(state.ledger.tip, '1a'.padStart(64, '0'))
  assert.equal(state.dropped.get('low'), 4)
  assert.equal(result?.worktree, '/workspace/demo-calc')
  assert.equal(result?.session, testScope.session)
  assert.equal(result?.removed, true)
  assert.equal(result?.sessionEnded, 'closed')
  assert.equal(result?.signals, 1)
  assert.equal(result?.turns[0]?.checkpoints?.pre, 'c1')
  assert.equal(result?.turns[0]?.duration_ms, 1200)
  assert.equal(result?.turns[0]?.status, 'ok')
  assert.deepEqual(result?.usage, { input: 42, output: 3, cache_read: 4, cache_write: 5, cost_usd: 0.012 })
  assert.deepEqual(state.usage, result?.usage)
  assert.equal(state.tools.values().next().value?.attrition[0]?.kind, 'truncated_json')
  assert.equal(state.tools.values().next().value?.result?.output_bytes, 12)
  assert.equal(state.approvals.get('a1')?.state, 'expired')
  assert.deepEqual(state.timelines.get(testScope.task)?.filter((item) => item.kind === 'event').map((item) => item.event.type), [
    'TurnStarted', 'CheckpointSaved', 'AssistantText', 'ApprovalRequested', 'GovernorSignal', 'PinInjected',
    'CriticReport', 'TurnInterrupted', 'TurnCompleted', 'RewindPerformed', 'SessionEnded',
  ])
  assert.equal(start.tasks.size, 0)
  assert.equal(start.lastSeq, 0)
})

test('joins broker-first and request-first records by session and call ID', () => {
  const first = project(initialState(), testEvent(1, 'PolicyDecided', { ...policy, source: 'codex_rpc' }))
  const second = project(first, testEvent(2, 'ToolRequested', fixtures.ToolRequested))
  const anotherSession = { ...testScope, session: 'session-b' }
  const third = project(second, testEvent(3, 'ToolRequested', fixtures.ToolRequested, anotherSession))
  const fourth = project(third, testEvent(4, 'ToolCompleted', fixtures.ToolCompleted, anotherSession))
  const last = project(fourth, testEvent(5, 'PolicyDecided', { ...policy, source: 'can_use_tool' }))

  const [gated, ungated] = last.tools.values()
  assert.deepEqual(gated?.decisions.map((decision) => decision.source), ['codex_rpc', 'can_use_tool'])
  assert.equal(gated?.ungated, false)
  assert.equal(ungated?.ungated, true)
  assert.equal(ungated?.result?.call_id, 'c1')
  assert.equal(last.timelines.get(testScope.task)?.length, 2)
  assert.equal(first.tools.values().next().value?.request, undefined)

  const joined = project(last, testEvent(6, 'PolicyDecided', policy, anotherSession))
  assert.equal([...joined.tools.values()][1]?.ungated, false)
})

test('tracks approvals from request through allow, deny, timeout and withdrawal', () => {
  let state = initialState()
  function emit<T extends EventType>(type: T, data: EventData[T]) {
    state = project(state, testEvent(state.lastSeq + 1, type, data))
  }

  for (const id of ['allow', 'deny', 'timeout', 'withdrawn']) {
    emit('ApprovalRequested', { ...pending, approval_id: id })
    assert.equal(state.approvals.get(id)?.state, 'pending')
  }
  emit('ApprovalResolved', { approval_id: 'allow', call_id: 'c1', decision: 'allow', by: 'human' })
  emit('ApprovalResolved', { approval_id: 'deny', call_id: 'c1', decision: 'deny', by: 'human', reason: 'out of scope' })
  emit('ApprovalResolved', { approval_id: 'timeout', call_id: 'c1', decision: 'deny', by: 'timeout' })
  emit('ApprovalExpired', { approval_id: 'withdrawn', call_id: 'c1', reason: 'withdrawn' })
  assert.deepEqual([...state.approvals.values()].map((approval) => approval.state), ['approved', 'denied', 'timed_out', 'expired'])
  assert.equal(state.approvals.get('deny')?.resolutionReason, 'out of scope')
  assert.equal(state.approvals.get('timeout')?.by, 'timeout')
  assert.equal(state.approvals.get('withdrawn')?.resolutionReason, 'withdrawn')
})

test('keeps managed Claude completion and ignores replayed and repeated completions', () => {
  let state: AppState = initialState()
  state = project(state, testEvent(1, 'TaskCreated', task))
  state = project(state, testEvent(2, 'TurnStarted', { prompt: 'Fix calc' }))
  const running = state
  state = project(state, testEvent(3, 'TurnCompleted', { status: 'ok', stop_reason: 'stop_hook', cost_usd: 1, duration_ms: 1 }))
  assert.equal(state.tasks.get(task.task_id)?.turns[0]?.status, 'running')
  assert.equal(state.usage.cost_usd, 0)
  state = project(state, testEvent(4, 'CheckpointSaved', { ...fixtures.CheckpointSaved, phase: 'post' }))
  assert.equal(state.tasks.get(task.task_id)?.turns[0]?.status, 'ok')
  const completion = testEvent(5, 'TurnCompleted', { status: 'ok', stop_reason: 'end_turn', cost_usd: 0.012, duration_ms: 3000 })
  const result = project(state, completion)
  assert.equal(project(result, completion), result)
  assert.equal(result.tasks.get(task.task_id)?.turns[0]?.stop_reason, 'end_turn')
  assert.equal(result.usage.cost_usd, 0.012)
  assert.equal(state.usage.cost_usd, 0)
  assert.equal(project(running, completion).tasks.get(task.task_id)?.turns[0]?.status, 'ok')
  const repeated = project(result, testEvent(6, 'TurnCompleted', { status: 'ok', cost_usd: 0.012 }))
  assert.equal(repeated.usage.cost_usd, 0.012)
  assert.equal(repeated.tasks.get(task.task_id)?.turns[0]?.duration_ms, 3000)
  assert.equal(repeated.tasks.get(task.task_id)?.turns[0]?.stop_reason, 'end_turn')
  assert.equal(repeated.timelines.get(task.task_id)?.filter((item) =>
    item.kind === 'event' && item.event.type === 'TurnCompleted').length, 1)
})

test('settles hook-only completions on an unclean restart without charging again', () => {
  const before = [
    testEvent(1, 'TaskCreated', task),
    testEvent(2, 'TurnStarted', fixtures.TurnStarted),
    testEvent(3, 'TurnCompleted', { status: 'ok', stop_reason: 'stop_hook', cost_usd: 1 }),
    testEvent(4, 'TurnStarted', fixtures.TurnStarted, { ...testScope, turn: 2 }),
  ].reduce(project, initialState())

  const after = project(before, testEvent(5, 'DaemonStarted', fixtures.DaemonStarted))
  assert.deepEqual(before.tasks.get(testScope.task)?.turns.map(({ status }) => status), ['running', 'running'])
  assert.deepEqual(after.tasks.get(testScope.task)?.turns.map(({ status }) => status), ['ok', 'running'])
  assert.equal(after.usage.cost_usd, 0)
  assert.equal(after.tasks.get(testScope.task)?.usage.cost_usd, 0)
})

test('keeps late assistant text with its original session and turn', () => {
  const first = (seq: number, text: string) => testEvent(seq, 'AssistantText', { text })
  const second = { ...testScope, turn: 2 }
  const other = { ...testScope, session: 'session-b' }
  const result = [
    testEvent(1, 'TurnStarted', fixtures.TurnStarted),
    first(2, 'start'),
    testEvent(3, 'TurnStarted', fixtures.TurnStarted, second),
    first(4, 'late'),
    testEvent(5, 'TurnStarted', fixtures.TurnStarted, other),
    testEvent(6, 'AssistantText', { text: 'other session' }, other),
  ].reduce(project, initialState())
  const { turns } = groupTimelineByTurn(result.timelines.get(testScope.task) ?? [])
  const texts = (scope: typeof testScope) => turns.get(turnKey(scope.session, scope.turn))?.flatMap((item) =>
    item.kind === 'event' && item.event.type === 'AssistantText' ? [item.event.data.text] : [])
  assert.deepEqual(texts(testScope), ['start', 'late'])
  assert.deepEqual(texts(second), [])
  assert.deepEqual(texts(other), ['other session'])
})

test('tracks possible_receipt_gap since the last clean DaemonStarted', () => {
  const withGap = project(initialState(), testEvent(1, 'DaemonStarted', {
    version: '0.1.0', pid: 100, prev_shutdown: 'unclean', possible_receipt_gap: true,
  }))
  assert.equal(withGap.receiptGap, true)

  const secondUnclean = project(withGap, testEvent(2, 'DaemonStarted', {
    version: '0.1.0', pid: 101, prev_shutdown: 'unclean', possible_receipt_gap: false,
  }))
  assert.equal(secondUnclean.receiptGap, true)

  const clean = project(secondUnclean, testEvent(3, 'DaemonStarted', {
    version: '0.1.0', pid: 102, prev_shutdown: 'clean',
  }))
  assert.equal(clean.receiptGap, false)
})
