import assert from 'node:assert/strict'
import { test } from 'node:test'
import { LiveFeed } from './feed.ts'
import type { FeedUpdate } from './feed.ts'

test('stops retrying an unavailable event stream and can be subscribed again', (context) => {
  context.mock.timers.enable({ apis: ['setTimeout'] })
  const sources: TestSource[] = []
  class TestSource extends EventTarget {
    readonly url: string

    constructor(url: string) {
      super()
      this.url = url
      sources.push(this)
    }
    onerror?: () => void
    closed = false
    close() { this.closed = true }
  }

  const property = Object.getOwnPropertyDescriptor(globalThis, 'EventSource')
  Object.defineProperty(globalThis, 'EventSource', { configurable: true, value: TestSource })
  context.after(() => {
    if (property) Object.defineProperty(globalThis, 'EventSource', property)
    else Reflect.deleteProperty(globalThis, 'EventSource')
  })

  const updates: FeedUpdate[] = []
  const stop = LiveFeed.subscribe((update) => updates.push(update), 17)
  for (let attempt = 0; attempt < 6; ++attempt) {
    const source = sources.at(-1)
    assert.ok(source)
    assert.equal(source.url, '/api/events?from=17')
    source.onerror?.()
    assert.equal(source.closed, true)
    context.mock.timers.tick(8000)
  }
  assert.equal(sources.length, 6)
  assert.deepEqual(updates.at(-1), { kind: 'connection', connection: {
    status: 'failed', message: 'Could not reconnect to the event stream.',
  } })
  stop()

  const retry = LiveFeed.subscribe((update) => updates.push(update), 17)
  const source = sources.at(-1)
  assert.equal(sources.length, 7)
  assert.ok(source)
  source.dispatchEvent(new MessageEvent('hello', { data: JSON.stringify({ last_seq: 17, version: 'test' }) }))
  assert.deepEqual(updates.at(-1), { kind: 'connection', connection: { status: 'online' } })
  retry()
  assert.equal(source.closed, true)
})
