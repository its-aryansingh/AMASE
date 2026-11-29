import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiError } from '../client.ts'
import type { State } from '../types.ts'
import { createScenarioEngine } from './engine.ts'

function pendingApproval(state: State) {
  const approval = Object.values(state.approvals).find((item) => item.state === 'pending')
  assert.ok(approval)
  return approval
}

async function runStory() {
  const engine = createScenarioEngine('two-agents')
  const state = await engine.api.getState()
  const approval = pendingApproval(state)
  assert.equal(Date.parse(approval.deadline) - engine.virtualTime(), 120_000)
  const calc = Object.values(state.tasks).find((task) => task.harness === 'claude')
  assert.ok(calc)
  await engine.advanceBy(370)
  await engine.api.decide(approval.id, { decision: 'allow' })
  assert.match(await engine.api.diff(calc.id, 2), /TestAddNegative/)
  const rewind = await engine.api.rewind(calc.id, { to_turn: 2, phase: 'pre' })
  assert.deepEqual(rewind.restored, ['calc/calc_test.go'])
  assert.deepEqual(rewind.removed, ['calc/notes.md'])
  const audit = await engine.api.verify()
  assert.equal(audit.ok, true)
  assert.equal(audit.records, 7)
  assert.match(audit.tip, /^[0-9a-f]{64}$/)
  return engine.getEvents()
}

test('the same story and actions produce identical sequence, times and hashes', async () => {
  const [a, b] = await Promise.all([runStory(), runStory()])
  assert.deepEqual(a.map(({ seq, ts, hash }) => [seq, ts, hash]), b.map(({ seq, ts, hash }) => [seq, ts, hash]))
  assert.equal(new Set(a.map((event) => event.hash)).size, a.length)
  assert.deepEqual(a.map((event) => event.seq), Array.from({ length: a.length }, (_, n) => n + 1))
})

test('replays real hook and broker order, including compaction pin and ungated call', async () => {
  const events = await runStory()
  const claude = events.filter((event) => event.task &&
    events.some((created) => created.type === 'TaskCreated' && created.data.harness === 'claude' && created.task === event.task))
  const records = claude.filter((event) => event.turn === 1).map((event) => event.type)
  assert.deepEqual(records.slice(0, 6), ['TurnStarted', 'CheckpointSaved', 'AssistantText', 'ToolRequested', 'PolicyDecided', 'ToolCompleted'])
  assert.deepEqual(records.slice(-4), ['UsageReported', 'TurnCompleted', 'CheckpointSaved', 'TurnCompleted'])
  assert.deepEqual(claude.flatMap((event) => event.type === 'ToolCompleted' && event.data.exit_code !== undefined
    ? [[event.data.call_id, event.data.is_error, event.data.exit_code]] : []), [
    ['calc-test-fail', true, 1], ['calc-test-pass', false, 0],
  ])
  assert.deepEqual(claude.filter((event) => event.turn === 2).slice(0, 3).map(({ type }) => type), [
    'PinInjected', 'TurnStarted', 'CheckpointSaved',
  ])
  const canary = events.filter((event) => 'call_id' in event.data && event.data.call_id === 'docs-canary')
  assert.deepEqual(canary.map((event) => event.type), ['PolicyDecided', 'ToolRequested'])
  assert.equal(canary[0]?.type === 'PolicyDecided' && canary[0].data.verdict, 'deny')
  const ungated = events.filter((event) => 'call_id' in event.data && event.data.call_id === 'docs-read')
  assert.deepEqual(ungated.map((event) => event.type), ['ToolRequested', 'ToolCompleted'])
})

test('supports deny, timeout, interrupt and repeated command errors', async () => {
  const denied = createScenarioEngine('two-agents')
  const first = pendingApproval(await denied.api.getState())
  await denied.api.decide(first.id, { decision: 'deny', reason: 'Out of scope' })
  assert.equal((await denied.api.getState()).approvals[first.id]?.state, 'denied')
  await assert.rejects(denied.api.decide(first.id, { decision: 'allow' }), (error) => error instanceof ApiError && error.status === 409)
  await assert.rejects(denied.api.decide('missing', { decision: 'allow' }), (error) => error instanceof ApiError && error.status === 404)

  const timed = createScenarioEngine('two-agents')
  const second = pendingApproval(await timed.api.getState())
  await timed.advanceBy(119_999)
  assert.equal((await timed.api.getState()).approvals[second.id]?.state, 'pending')
  await timed.advanceBy(1)
  assert.equal((await timed.api.getState()).approvals[second.id]?.state, 'timed_out')

  const interrupted = createScenarioEngine('two-agents')
  const third = pendingApproval(await interrupted.api.getState())
  await interrupted.api.interrupt(third.task)
  const after = await interrupted.api.getState()
  assert.equal(after.approvals[third.id]?.state, 'expired')
  assert.equal(after.tasks[third.task]?.turns?.[0]?.status, 'interrupted')
  assert.equal((await interrupted.api.verify()).records, 6)
})

test('creates tasks and accepts another turn once the scheduled turn is finished', async () => {
  const engine = createScenarioEngine('recovery')
  const initial = await engine.api.getState()
  const repo = Object.keys(initial.repos)[0]
  assert.ok(repo)
  const { task_id } = await engine.api.createTask({ repo, harness: 'acp', agent: 'gemini', prompt: 'Assess the test suite' })
  await assert.rejects(engine.api.sendTurn(task_id, { prompt: 'Follow up' }), (error) => error instanceof ApiError && error.status === 409)
  await engine.advanceBy(850)
  assert.equal(await engine.api.diff(task_id, 1), '')
  assert.deepEqual(await engine.api.sendTurn(task_id, { prompt: 'Follow up' }), { turn: 2 })
  await engine.advanceBy(850)
  assert.deepEqual((await engine.api.getState()).tasks[task_id]?.turns?.map((turn) => turn.status), ['ok', 'ok'])
})

test('recovery records interruptions, expired approvals and repository registration after restart', async () => {
  const engine = createScenarioEngine('recovery')
  const events = await engine.getEvents()
  const [restart, , expired, registration] = events.slice(-4)
  assert.deepEqual(events.slice(-4).map(({ type }) => type), ['DaemonStarted', 'TurnInterrupted', 'ApprovalExpired', 'RepoRegistered'])
  assert.equal(restart?.type, 'DaemonStarted')
  assert.equal(restart.data.possible_receipt_gap, true)
  const state = await engine.api.getState()
  assert.equal(Object.values(state.tasks)[0]?.turns?.[0]?.status, 'interrupted')
  assert.equal(Object.values(state.approvals)[0]?.state, 'expired')
  assert.equal(expired?.repo, undefined)
  assert.equal(registration?.repo, Object.values(state.tasks)[0]?.repo_id)
})

test('feed resumes at the requested sequence and unsubscribes cleanly', async () => {
  const engine = createScenarioEngine('recovery')
  const records = await engine.getEvents()
  const received: number[] = []
  let unsubscribe: (() => void) | undefined
  await new Promise<void>((resolve, reject) => {
    unsubscribe = engine.feed.subscribe((update) => {
      if (update.kind === 'event') received.push(update.event.seq)
      if (update.kind === 'connection' && update.connection.status === 'failed') reject(new Error(update.connection.message))
      if (update.kind === 'connection' && update.connection.status === 'online') resolve()
    }, records.length - 2)
  })
  unsubscribe?.()
  assert.deepEqual(received, [records.length - 1, records.length])
  const state = await engine.api.getState()
  const repo = Object.keys(state.repos)[0]
  assert.ok(repo)
  await engine.api.createTask({ repo, harness: 'codex', prompt: 'Follow up' })
  assert.equal(received.length, 2)
})

test('the empty scenario registers a repository and starts without tasks', async () => {
  const engine = createScenarioEngine('empty')
  assert.deepEqual((await engine.getEvents()).map(({ type }) => type), ['DaemonStarted', 'RepoRegistered'])
  const state = await engine.api.getState()
  assert.equal(Object.keys(state.repos).length, 1)
  assert.deepEqual(state.tasks, {})
  assert.deepEqual(state.approvals, {})
})
