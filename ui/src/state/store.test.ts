import assert from 'node:assert/strict'
import { test } from 'node:test'
import { testEvent } from '../api/test-events.ts'
import type { State } from '../api/types.ts'
import { eligibleRepos } from './selectors.ts'
import { createStore } from './store.ts'

test('paints a snapshot, then projects a frame of replay exactly once', () => {
  const scheduled: FrameRequestCallback[] = []
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'requestAnimationFrame')
  Object.defineProperty(globalThis, 'requestAnimationFrame', {
    configurable: true, value: (next: FrameRequestCallback) => scheduled.push(next),
  })

  try {
    const snapshot: State = {
      last_seq: 2, daemon: { started_seq: 1, version: '0.1.0', prev_shutdown: 'clean', running: true },
      repos: {}, tasks: {}, approvals: {},
      usage: { input: 24, output: 3, cache_read: 8, cache_write: 0, cost_usd: 0 },
    }
    const store = createStore(snapshot)
    let notifications = 0
    const unsubscribe = store.subscribe(() => { notifications++ })
    assert.equal(store.getSnapshot().usage, snapshot.usage)
    store.enqueue({ kind: 'connection', connection: { status: 'replaying', received: 0, target: 2 } })
    store.enqueue({ kind: 'event', event: testEvent(1, 'DaemonStarted', { pid: 1, version: '0.1.0', prev_shutdown: 'clean' }) })
    assert.equal(scheduled.length, 1)
    scheduled.shift()?.(0)
    assert.equal(store.getSnapshot().usage, snapshot.usage)
    assert.equal(notifications, 1)

    store.enqueue({ kind: 'event', event: testEvent(2, 'UsageReported', {
      message_id: 'provider-1', input: 24, output: 3, cache_read: 8, cache_write: 0,
    }) })
    store.enqueue({ kind: 'connection', connection: { status: 'online' } })
    assert.equal(scheduled.length, 1)
    scheduled.shift()?.(16)
    assert.deepEqual(store.getSnapshot().usage, snapshot.usage)
    assert.equal(store.getSnapshot().connection.status, 'online')
    assert.equal(store.getSnapshot().lastSeq, 2)
    assert.equal(notifications, 2)
    unsubscribe()
  } finally {
    if (descriptor) Object.defineProperty(globalThis, 'requestAnimationFrame', descriptor)
    else Reflect.deleteProperty(globalThis, 'requestAnimationFrame')
  }
})

test('uses snapshot repositories until replay reaches the snapshot boot', () => {
  const scheduled: FrameRequestCallback[] = []
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'requestAnimationFrame')
  Object.defineProperty(globalThis, 'requestAnimationFrame', {
    configurable: true, value: (next: FrameRequestCallback) => scheduled.push(next),
  })

  try {
    const old = { repo_id: 'old', path: '/workspace/old' }
    const current = { repo_id: 'current', path: '/workspace/current' }
    const boot = { pid: 1, version: '0.1.0', prev_shutdown: 'clean' } as const
    const store = createStore({
      last_seq: 5, daemon: { started_seq: 3, version: boot.version, prev_shutdown: boot.prev_shutdown, running: true },
      repos: { old: old.path, current: current.path }, tasks: {}, approvals: {},
      usage: { input: 0, output: 0, cache_read: 0, cache_write: 0, cost_usd: 0 },
    })
    const choices = () => [...eligibleRepos(store.getSnapshot()).keys()]
    assert.deepEqual(choices(), ['old', 'current'])

    store.enqueue({ kind: 'event', event: testEvent(1, 'DaemonStarted', boot) })
    store.enqueue({ kind: 'event', event: testEvent(2, 'RepoRegistered', old) })
    scheduled.shift()?.(0)
    assert.deepEqual(choices(), ['old', 'current'])

    store.enqueue({ kind: 'event', event: testEvent(3, 'DaemonStarted', { ...boot, pid: 2 }) })
    scheduled.shift()?.(16)
    assert.deepEqual(choices(), [])

    store.enqueue({ kind: 'event', event: testEvent(4, 'RepoRegistered', current) })
    scheduled.shift()?.(32)
    assert.deepEqual(choices(), ['current'])
    assert.equal(store.getSnapshot().repos.get('old'), old.path)
  } finally {
    if (descriptor) Object.defineProperty(globalThis, 'requestAnimationFrame', descriptor)
    else Reflect.deleteProperty(globalThis, 'requestAnimationFrame')
  }
})
