import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiError } from './client.ts'
import { apiErrorToast, mapApiError, notReadyMessage } from './errors.ts'

test('maps not_ready command errors and keeps verify separate', () => {
  const err = new ApiError(503, 'not_ready', 'workspace commands not ready')
  assert.deepEqual(mapApiError(err, 'sendTurn'), {
    message: notReadyMessage,
    unauthorized: false,
    notReady: true,
  })
  assert.equal(apiErrorToast(err), notReadyMessage)

  assert.deepEqual(mapApiError(new ApiError(503, 'not_ready', 'audit verifier not configured'), 'verify'), {
    message: 'Ledger unavailable',
    unauthorized: false,
    notReady: false,
  })
})

test('maps sendTurn 409, decide 409/404, 401, and default messages', () => {
  assert.equal(apiErrorToast(new ApiError(409, 'turn_in_progress', 'raw'), 'sendTurn'), 'A turn is already running.')
  assert.equal(apiErrorToast(new ApiError(409, 'already_resolved', 'raw'), 'decide'), 'This approval was already resolved.')
  assert.equal(apiErrorToast(new ApiError(404, 'not_found', 'raw'), 'decide'), 'This approval no longer exists.')

  assert.deepEqual(mapApiError(new ApiError(401, 'unauthorized', 'authentication required'), 'createTask'), {
    message: 'authentication required',
    unauthorized: true,
    notReady: false,
  })
  assert.deepEqual(mapApiError(new ApiError(401, 'unauthorized', 'authentication required'), 'verify'), {
    message: 'authentication required',
    unauthorized: true,
    notReady: false,
  })

  assert.equal(apiErrorToast(new ApiError(400, 'invalid_request', 'prompt is required'), 'sendTurn'), 'prompt is required')
  assert.equal(apiErrorToast(new ApiError(409, 'other', 'Conflict from server'), 'createTask'), 'Conflict from server')
  assert.equal(apiErrorToast(new TypeError('network'), 'sendTurn', 'Custom fallback'), 'Custom fallback')
})
