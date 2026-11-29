import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createScenarioEngine } from '../api/scenario/engine.ts'
import { initialState, project, projectFrame } from './projection.ts'

test('projects the 2,000-event stress demo in under 200 ms', async (context) => {
  const events = await createScenarioEngine('stress').getEvents()
  assert.equal(events.length, 2_000)
  const updates = events.map((event) => ({ kind: 'event', event }) as const)

  const start = performance.now()
  const state = projectFrame(initialState(), updates)
  const elapsed = performance.now() - start

  assert.equal(state.lastSeq, events.length)
  assert.equal(state.tasks.size, 4)
  assert.ok([...state.tasks.values()].every(({ turns }) => turns.length === 8 && turns.every(({ status }) => status === 'ok')))
  assert.equal(state.tools.size, 384)
  assert.equal(state.dropped.get('low'), 3)
  context.diagnostic('Projection: ' + elapsed.toFixed(1) + ' ms')
  assert.ok(elapsed < 200, 'Expected projection under 200 ms, took ' + elapsed.toFixed(1) + ' ms')

  const split = 50
  const firstFrame = projectFrame(initialState(), updates.slice(0, split))
  const toolSnapshot = new Map(firstFrame.tools)
  assert.deepEqual(projectFrame(firstFrame, updates.slice(split)), state)
  assert.deepEqual(firstFrame.tools, toolSnapshot)
  assert.deepEqual(events.slice(0, split).reduce(project, initialState()), firstFrame)
})
