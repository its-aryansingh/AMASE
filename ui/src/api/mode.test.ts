import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiError } from './client.ts'
import type { Api } from './client.ts'
import type { Feed } from './feed.ts'
import { resolveRuntime } from './mode.ts'
import type { State } from './types.ts'

const stubFeed: Feed = { subscribe: () => () => {} }

function stubApi(getState: Api['getState']): Api {
  return {
    harnesses: async () => [],
    resolveIssue: async () => { throw new Error('Unexpected issue request') },
    compare: async () => { throw new Error('Unexpected compare request') },
    getState,
    createTask: async () => ({ task_id: 't1' }),
    sendTurn: async () => ({ turn: 1 }),
    interrupt: async () => {},
    decide: async () => {},
    diff: async () => '',
    rewind: async () => ({ to_ref: '', undo_ref: '' }),
    verify: async () => ({ ok: true, records: 0, tip: '' }),
  }
}

const sampleSnapshot: State = {
  last_seq: 1,
  daemon: { started_seq: 1, version: '0.1.0', prev_shutdown: 'clean', running: true },
  repos: {},
  tasks: {},
  approvals: {},
  usage: { input: 0, output: 0, cache_read: 0, cache_write: 0, cost_usd: 0 },
}

test('returns unauthorized when getState returns 401 in production or development', async () => {
  const api = stubApi(async () => { throw new ApiError(401, 'unauthorized', 'authentication required') })
  const prod = await resolveRuntime(new URLSearchParams(), false, new AbortController().signal, { api, feed: stubFeed })
  assert.deepEqual(prod, { auth: 'unauthorized' })

  const dev = await resolveRuntime(new URLSearchParams(), true, new AbortController().signal, { api, feed: stubFeed })
  assert.deepEqual(dev, { auth: 'unauthorized' })
})

test('keeps live feed in production on network/404 failure and falls back to demo in dev only', async () => {
  const networkApi = stubApi(async () => { throw new TypeError('Failed to fetch') })
  const prod = await resolveRuntime(new URLSearchParams(), false, new AbortController().signal, { api: networkApi, feed: stubFeed })
  assert.equal(prod.auth, 'authorized')
  if (prod.auth === 'authorized') {
    assert.equal(prod.demo, false)
    assert.equal(prod.snapshot, undefined)
    assert.equal(prod.api, networkApi)
    assert.equal(prod.feed, stubFeed)
  }

  const notFoundApi = stubApi(async () => { throw new ApiError(404, 'http_error', 'Not Found') })
  const prod404 = await resolveRuntime(new URLSearchParams(), false, new AbortController().signal, { api: notFoundApi, feed: stubFeed })
  assert.equal(prod404.auth, 'authorized')
  if (prod404.auth === 'authorized') {
    assert.equal(prod404.demo, false)
    assert.equal(prod404.snapshot, undefined)
  }

  const dev = await resolveRuntime(new URLSearchParams(), true, new AbortController().signal, { api: networkApi, feed: stubFeed })
  assert.equal(dev.auth, 'authorized')
  if (dev.auth === 'authorized') {
    assert.equal(dev.demo, true)
  }
})

test('returns live snapshot when getState succeeds', async () => {
  const api = stubApi(async () => sampleSnapshot)
  const runtime = await resolveRuntime(new URLSearchParams(), false, new AbortController().signal, { api, feed: stubFeed })
  assert.equal(runtime.auth, 'authorized')
  if (runtime.auth === 'authorized') {
    assert.equal(runtime.demo, false)
    assert.equal(runtime.snapshot, sampleSnapshot)
  }
})
