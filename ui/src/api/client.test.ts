import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiError, createApi } from './client.ts'
import type { FetchLike } from './client.ts'

interface RecordedCall {
  url: string
  init?: RequestInit
}

function mockFetch(handler: (url: string, init?: RequestInit) => Response | Promise<Response>) {
  const calls: RecordedCall[] = []
  const fetchFn: FetchLike = async (input, init) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
    calls.push({ url, init })
    return handler(url, init)
  }
  return { api: createApi(fetchFn), calls }
}

function jsonResponse(status: number, body: unknown, statusText = '') {
  return new Response(JSON.stringify(body), {
    status,
    statusText,
    headers: { 'Content-Type': 'application/json' },
  })
}

test('maps error status codes, codes, invalid JSON, and non-JSON error bodies', async () => {
  const cases = [
    { status: 401, code: 'unauthorized', message: 'authentication required' },
    { status: 403, code: 'forbidden', message: 'origin not allowed' },
    { status: 409, code: 'turn_in_progress', message: 'A turn is already running.' },
    { status: 503, code: 'not_ready', message: 'workspace commands not ready' },
  ]
  for (const item of cases) {
    const { api } = mockFetch(() => jsonResponse(item.status, { error: { code: item.code, message: item.message } }))
    await assert.rejects(
      api.sendTurn('tsk-1', { prompt: 'hi' }),
      (error: unknown) => error instanceof ApiError &&
        error.status === item.status &&
        error.code === item.code &&
        error.message === item.message,
    )
  }

  const nonJson = mockFetch(() => new Response('<html>Bad Gateway</html>', {
    status: 502,
    statusText: 'Bad Gateway',
    headers: { 'Content-Type': 'text/html' },
  }))
  await assert.rejects(
    nonJson.api.verify(),
    (error: unknown) => error instanceof ApiError &&
      error.status === 502 &&
      error.code === 'http_error' &&
      error.message === 'Bad Gateway',
  )

  const invalidJsonOk = mockFetch(() => new Response('{not json', { status: 200 }))
  await assert.rejects(
    invalidJsonOk.api.getState(),
    (error: unknown) => error instanceof ApiError && error.status === 200 && error.code === 'invalid_response',
  )

  const badShapeOk = mockFetch(() => jsonResponse(200, { ok: 'yes' }))
  await assert.rejects(
    badShapeOk.api.verify(),
    (error: unknown) => error instanceof ApiError && error.status === 200 && error.code === 'invalid_response',
  )
})

test('sends CSRF and JSON Content-Type headers on POST only and keeps credentials same-origin', async () => {
  const { api, calls } = mockFetch((url) => {
    if (url === '/api/audit/verify') return jsonResponse(200, { ok: true, records: 0, tip: '' })
    if (url.endsWith('/turns')) return jsonResponse(200, { turn: 2 })
    return new Response(null, { status: 204 })
  })

  await api.verify()
  const getCall = calls.at(-1)
  assert.ok(getCall)
  assert.equal(getCall.init?.credentials, 'same-origin')
  assert.equal(getCall.init?.method, undefined)
  assert.equal(getCall.init?.headers, undefined)

  await api.sendTurn('tsk-1', { prompt: 'run tests' })
  const postCall = calls.at(-1)
  assert.ok(postCall)
  assert.equal(postCall.init?.credentials, 'same-origin')
  assert.equal(postCall.init?.method, 'POST')
  assert.deepEqual(postCall.init?.headers, { 'Content-Type': 'application/json', 'X-AMASE-CSRF': '1' })
  assert.equal(postCall.init?.body, JSON.stringify({ prompt: 'run tests' }))

  await api.interrupt('tsk-1')
  const interruptCall = calls.at(-1)
  assert.equal(interruptCall?.init?.method, 'POST')
  assert.deepEqual(interruptCall?.init?.headers, { 'Content-Type': 'application/json', 'X-AMASE-CSRF': '1' })
  assert.equal(interruptCall?.init?.body, '{}')
})

test('encodes task and approval IDs in paths and returns diff as plain text', async () => {
  const patch = 'diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new\n'
  const { api, calls } = mockFetch((url) => {
    if (url.endsWith('/diff')) return new Response(patch, { status: 200, headers: { 'Content-Type': 'text/x-diff' } })
    if (url.endsWith('/rewind')) return jsonResponse(200, { to_ref: 'refs/amase/pre/1', undo_ref: 'refs/amase/undo/1' })
    return new Response(null, { status: 204 })
  })

  await api.decide('apr/a?b#c', { decision: 'deny', reason: 'unsafe' })
  assert.equal(calls.at(-1)?.url, '/api/approvals/apr%2Fa%3Fb%23c')

  const text = await api.diff('task/1 2', 3)
  assert.equal(calls.at(-1)?.url, '/api/tasks/task%2F1%202/turns/3/diff')
  assert.equal(calls.at(-1)?.init?.credentials, 'same-origin')
  assert.equal(calls.at(-1)?.init?.headers, undefined)
  assert.equal(text, patch)

  await api.rewind('task/1 2', { to_turn: 3, phase: 'pre' })
  assert.equal(calls.at(-1)?.url, '/api/tasks/task%2F1%202/rewind')
})
