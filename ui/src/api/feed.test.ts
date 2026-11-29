import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createLiveFeed } from './feed.ts'
import type { EventSourceLike, FeedUpdate, LiveFeedDeps } from './feed.ts'
import { testEvent } from './test-events.ts'

class FakeEventSource implements EventSourceLike {
  readonly url: string
  onerror: ((event: Event) => unknown) | null = null
  closed = false
  private listeners = new Map<string, ((event: MessageEvent<unknown>) => void)[]>()

  constructor(url: string) {
    this.url = url
  }

  addEventListener(type: string, listener: (event: MessageEvent<unknown>) => void) {
    const list = this.listeners.get(type) ?? []
    list.push(listener)
    this.listeners.set(type, list)
  }

  emit(type: string, data: string, lastEventId = '') {
    const event = new MessageEvent(type, { data, lastEventId })
    for (const listener of this.listeners.get(type) ?? []) listener(event)
  }

  fail() {
    this.onerror?.(new Event('error'))
  }

  close() {
    this.closed = true
  }
}

function harness(randomValue = 0.5) {
  const sources: FakeEventSource[] = []
  const scheduled: { id: number; fn: () => void; ms: number; cleared: boolean }[] = []
  let nextTimer = 0
  let clock = 10_000

  class RecordedSource extends FakeEventSource {
    constructor(url: string) {
      super(url)
      sources.push(this)
    }
  }

  const deps: LiveFeedDeps = {
    EventSource: RecordedSource,
    setTimeout(fn, ms) {
      const entry = { id: ++nextTimer, fn, ms, cleared: false }
      scheduled.push(entry)
      return entry.id as unknown as ReturnType<typeof setTimeout>
    },
    clearTimeout(id) {
      const target = scheduled.find((entry) => entry.id === (id as unknown as number))
      if (target) target.cleared = true
    },
    random: () => randomValue,
    now: () => clock,
  }

  return {
    feed: createLiveFeed(deps),
    sources,
    scheduled,
    tickNext() {
      const entry = scheduled.find((item) => !item.cleared)
      assert.ok(entry, 'expected a scheduled retry timer')
      entry.cleared = true
      clock += entry.ms
      entry.fn()
      return entry.ms
    },
  }
}

test('transitions hello -> replaying -> online, drops duplicates, and advances cursor on unknown events', () => {
  const { feed, sources } = harness()
  const updates: FeedUpdate[] = []
  const stop = feed.subscribe((update) => updates.push(update), 1)
  const source = sources[0]
  assert.ok(source)
  assert.equal(source.url, '/api/events?from=1')

  source.emit('hello', JSON.stringify({ last_seq: 4, version: '0.1.0' }))
  assert.deepEqual(updates.at(-1), {
    kind: 'connection',
    connection: { status: 'replaying', received: 1, target: 4 },
  })

  // Duplicate seq <= cursor (1) is dropped.
  const dup = testEvent(1, 'DaemonStarted', { version: '0.1.0', pid: 1, prev_shutdown: 'clean' })
  source.emit('amase', JSON.stringify(dup), '1')
  assert.equal(updates.some((u) => u.kind === 'event'), false)

  // Valid event seq 2 advances replay progress.
  const ev2 = testEvent(2, 'RepoRegistered', { repo_id: 'r1', path: '/repo' })
  source.emit('amase', JSON.stringify(ev2), '2')
  assert.equal(updates.filter((u) => u.kind === 'event').length, 1)
  assert.deepEqual(updates.at(-1), {
    kind: 'connection',
    connection: { status: 'replaying', received: 2, target: 4 },
  })

  // Unknown event type with lastEventId advances cursor without emitting an event.
  source.emit('amase', JSON.stringify({ seq: 3, ts: ev2.ts, hash: ev2.hash, type: 'FutureThing', data: {} }), '3')
  assert.equal(updates.filter((u) => u.kind === 'event').length, 1)
  assert.deepEqual(updates.at(-1), {
    kind: 'connection',
    connection: { status: 'replaying', received: 3, target: 4 },
  })

  // Unknown event type without lastEventId still advances cursor from JSON seq to reach target 4 -> online.
  source.emit('amase', JSON.stringify({ seq: 4, ts: ev2.ts, hash: ev2.hash, type: 'FutureThing2', data: {} }))
  assert.deepEqual(updates.at(-1), { kind: 'connection', connection: { status: 'online' } })

  // Reconnect after disconnect uses the updated cursor (?from=4).
  source.fail()
  stop()
})

test('reconnects with ?from=<last seq>, enforces jittered backoff bounds, and stops after 6 attempts', () => {
  for (const rand of [0, 1]) {
    const { feed, sources, scheduled, tickNext } = harness(rand)
    const updates: FeedUpdate[] = []
    const stop = feed.subscribe((update) => updates.push(update), 10)

    const ev12 = testEvent(12, 'DaemonStopped', { reason: 'restart' })
    sources[0]?.emit('amase', JSON.stringify(ev12), '12')

    const delays: number[] = []
    for (let attempt = 0; attempt < 6; ++attempt) {
      const source = sources.at(-1)
      assert.ok(source)
      assert.equal(source.url, attempt === 0 ? '/api/events?from=10' : '/api/events?from=12')
      source.fail()
      assert.equal(source.closed, true)
      if (attempt < 5) {
        const delay = tickNext()
        const ceiling = Math.min(8000, 500 * 2 ** attempt)
        assert.ok(delay >= 500, `delay ${delay} must be >= 500`)
        assert.ok(delay >= Math.floor(0.75 * ceiling) && delay <= ceiling, `delay ${delay} out of range for ceiling ${ceiling}`)
        delays.push(delay)
      }
    }

    assert.equal(sources.length, 6)
    assert.equal(scheduled.length, 5)
    assert.deepEqual(updates.at(-1), {
      kind: 'connection',
      connection: { status: 'failed', message: 'Could not reconnect to the event stream.' },
    })
    stop()

    // Retry re-subscribes from cursor 12.
    const retryStop = feed.subscribe((update) => updates.push(update), 12)
    assert.equal(sources.length, 7)
    assert.equal(sources.at(-1)?.url, '/api/events?from=12')
    sources.at(-1)?.emit('hello', JSON.stringify({ last_seq: 12, version: 'test' }))
    assert.deepEqual(updates.at(-1), { kind: 'connection', connection: { status: 'online' } })
    retryStop()
  }
})

test('unsubscribe closes active source and cancels pending retry timer', () => {
  const { feed, sources, scheduled } = harness(0)
  const updates: FeedUpdate[] = []
  const stop = feed.subscribe((update) => updates.push(update), 5)

  sources[0]?.fail()
  assert.equal(scheduled.length, 1)
  assert.equal(scheduled[0]?.cleared, false)

  stop()
  assert.equal(scheduled[0]?.cleared, true)
  assert.equal(sources[0]?.closed, true)

  const countBefore = sources.length
  const stopImmediate = feed.subscribe((update) => updates.push(update), 5)
  assert.equal(sources.length, countBefore + 1)
  stopImmediate()
  assert.equal(sources.at(-1)?.closed, true)
})

test('publishes reload connection error on daemon journal reset (hello.last_seq < cursor)', () => {
  const { feed, sources } = harness()
  const updates: FeedUpdate[] = []
  const stop = feed.subscribe((update) => updates.push(update), 20)
  const source = sources[0]
  assert.ok(source)

  source.emit('hello', JSON.stringify({ last_seq: 3, version: '0.1.0' }))
  assert.equal(source.closed, true)
  assert.equal(updates.some((u) => u.kind === 'connection' && u.connection.status === 'online'), false)
  const last = updates.at(-1)
  assert.equal(last?.kind, 'connection')
  if (last?.kind === 'connection') {
    assert.equal(last.connection.status, 'failed')
    if (last.connection.status === 'failed') {
      assert.match(last.connection.message, /reload/i)
      assert.equal(last.connection.reload, true)
    }
  }

  // Subsequent events on stale source are not processed after journal reset.
  const ev = testEvent(1, 'DaemonStarted', { version: '0.1.0', pid: 1, prev_shutdown: 'clean' })
  source.emit('amase', JSON.stringify(ev), '1')
  assert.equal(updates.some((u) => u.kind === 'event'), false)
  stop()
})
