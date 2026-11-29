import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createScenarioEngine } from '../api/scenario/engine.ts'
import { parseDiff } from '../lib/diff.ts'
import { bestValue, compareMetrics, isTestCommand, unionChangedFiles } from './compareMetrics.ts'
import { initialState, project } from './projection.ts'

test('detects test runners at command boundaries', () => {
  for (const command of ['go test ./...', 'pytest -q', 'npm run test', 'pnpm test', 'yarn run test', 'vitest run', 'jest',
    'cargo test', 'mvn test', './gradlew test', 'gradle test', 'cd calc && go test', '/bin/bash -lc "go test ./..."',
    'powershell.exe -NoProfile -Command "go test ./..."']) {
    assert.equal(isTestCommand(command), true, command)
  }
  for (const command of ['go testdata', 'go testify', 'npm run test:data', 'echo go test', 'jestify', 'git status']) {
    assert.equal(isTestCommand(command), false, command)
  }
})

test('compare demo projects live metrics and finished-only markers from its event stream', async () => {
  const engine = createScenarioEngine('compare')
  const fromEvents = async () => {
    const state = (await engine.getEvents()).reduce(project, initialState())
    return new Map([...state.tasks.values()].map((task) => [task.harness, compareMetrics(task, state, engine.virtualTime())]))
  }
  await engine.advanceBy(30_000)
  const active = await fromEvents()
  assert.equal(active.get('claude')?.status, 'Working')
  assert.equal(active.get('claude')?.durationMs, 30_000)
  assert.equal(active.get('claude')?.lastTest?.exitCode, 1)
  assert.equal(active.get('codex')?.status, 'Needs approval')
  assert.deepEqual(active.get('codex')?.tools, { requested: 7, allowed: 3, denied: 1, human: 0, ungated: 2 })
  await engine.advanceBy(20_000)
  assert.equal(bestValue(await fromEvents()).size, 0)
  await engine.advanceBy(10_000)
  const finished = await fromEvents()
  assert.equal(finished.get('claude')?.tools.requested, 11)
  assert.equal(finished.get('claude')?.durationMs, 58_000)
  assert.equal(finished.get('claude')?.shadowUsd, 0.094)
  assert.equal(finished.get('codex')?.tools.human, 1)
  assert.equal(finished.get('codex')?.shadowUsd, 0.052)
  assert.deepEqual(bestValue(finished).get('codex'), ['lowest cost', 'fewest steps', 'exit 0'])
  assert.deepEqual(bestValue(finished).get('claude'), ['exit 0'])
})

test('file totals union paths and accumulate churn across turns', async () => {
  const engine = createScenarioEngine('compare')
  await engine.advanceBy(60_000)
  const diffs = await Promise.all(Object.values((await engine.api.getState()).tasks)
    .map(async ({ id }) => parseDiff(await engine.api.diff(id, 1))))
  const totals = unionChangedFiles(diffs)
  assert.equal(totals.changed, 2)
  assert.equal(totals.added, 8)
  assert.equal(totals.removed, 2)
  assert.deepEqual(totals.entries.map(({ path }) => path).sort(), ['calc/calc.go', 'calc/calc_test.go'])
})
