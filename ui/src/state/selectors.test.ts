import assert from 'node:assert/strict'
import { test } from 'node:test'
import { testEvent, testScope } from '../api/test-events.ts'
import { emptyUsage, initialState } from './model.ts'
import type { ProjectedTask } from './model.ts'
import { project } from './projection.ts'
import { cacheHitPercent, eligibleRepos, pendingApprovals, shadowPrice, taskChip } from './selectors.ts'

test('only offers repositories registered since the latest daemon start', () => {
  const boot = { pid: 1, version: '0.1.0', prev_shutdown: 'clean' } as const
  const shared = { repo_id: 'shared', path: '/workspace/shared' }
  const retired = { repo_id: 'retired', path: '/workspace/retired' }
  const added = { repo_id: 'added', path: '/workspace/added' }
  let state = project(initialState(), testEvent(1, 'DaemonStarted', boot))
  state = project(state, testEvent(2, 'RepoRegistered', shared))
  state = project(state, testEvent(3, 'RepoRegistered', retired))
  assert.deepEqual([...eligibleRepos(state).keys()], ['shared', 'retired'])

  state = project(state, testEvent(4, 'DaemonStarted', { ...boot, pid: 2 }))
  assert.equal(eligibleRepos(state).size, 0)
  state = project(state, testEvent(5, 'RepoRegistered', added))
  state = project(state, testEvent(6, 'RepoRegistered', shared))
  assert.deepEqual([...eligibleRepos(state)], [['added', added.path], ['shared', shared.path]])
  assert.equal(state.repos.get('retired'), retired.path)
})

test('prioritizes approvals, working state, signals, terminal state and idle', () => {
  const turn = { n: 1, session: 'session-a', status: 'running', prompt: 'hello', signal: true }
  const task: ProjectedTask = {
    id: testScope.task, repo_id: testScope.repo, harness: 'claude', base_ref: 'HEAD', prompt: 'Fix calc',
    turns: [turn], usage: emptyUsage(), signals: 3,
  }
  const state = initialState()
  const awaiting = project(state, testEvent(1, 'ApprovalRequested', {
    approval_id: 'a', call_id: 'c', tool: 'Bash', deadline: '2026-11-29T10:02:00Z',
  }))
  assert.equal(taskChip(awaiting, task), 'Needs approval')
  assert.equal(taskChip(state, task), 'Working')
  assert.equal(taskChip(state, { ...task, turns: [{ ...turn, status: 'error' }] }), 'Signal')
  assert.equal(taskChip(state, { ...task, turns: [{ ...turn, status: 'error', signal: false }] }), 'Error')
  assert.equal(taskChip(state, { ...task, turns: [{ ...turn, status: 'interrupted', signal: false }] }), 'Interrupted')
  assert.equal(taskChip(state, { ...task, turns: [turn, { ...turn, n: 2, status: 'ok', signal: false }] }), 'Green')
  assert.equal(taskChip(state, { ...task, turns: [] }), 'Idle')
})

test('computes cache hit using input, reads and writes, and returns shadow price', () => {
  assert.equal(cacheHitPercent(emptyUsage()), 0)
  assert.equal(cacheHitPercent({ cache_read: 75, cache_write: 15, input: 10 }), 75)
  assert.equal(cacheHitPercent({ cache_read: 15, cache_write: 0, input: 0 }), 100)
  assert.equal(cacheHitPercent({ cache_read: 0, cache_write: 4, input: 3 }), 0)
  assert.equal(shadowPrice({ cost_usd: 0.013 }), 0.013)
})

test('lists pending approvals by earliest deadline with stable ties', () => {
  let state = initialState()
  for (const [id, minute] of [['b', '01'], ['a', '01'], ['c', '02'], ['d', '00']] as const) {
    state = project(state, testEvent(state.lastSeq + 1, 'ApprovalRequested', {
      approval_id: id, call_id: id, tool: 'Read', deadline: '2026-11-29T10:' + minute + ':00Z',
    }))
  }
  state = project(state, testEvent(5, 'ApprovalExpired', { approval_id: 'd', call_id: 'd', reason: 'withdrawn' }))
  assert.deepEqual(pendingApprovals(state).map((approval) => approval.id), ['a', 'b', 'c'])
})
