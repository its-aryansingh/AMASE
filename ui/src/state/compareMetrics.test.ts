import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createScenarioEngine } from '../api/scenario/engine.ts'
import { testEvent, testScope } from '../api/test-events.ts'
import { commandPreview, isTestCommand } from '../lib/compareCommand.ts'
import { parseDiff } from '../lib/diff.ts'
import { bestValue, compareMetrics, unionChangedFiles } from './compareMetrics.ts'
import { initialState, project } from './projection.ts'
import { totalInputTokens } from './selectors.ts'

const powershell = '"C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe"'

function taskCreated(seq: number, harness: string, scope = testScope) {
  return testEvent(seq, 'TaskCreated', {
    task_id: scope.task, repo_id: scope.repo, harness, base_ref: 'HEAD', prompt: 'Fix calc',
  }, scope)
}

function metricsFor(state: ReturnType<typeof initialState>, taskId = testScope.task, now = 0) {
  const task = state.tasks.get(taskId)
  assert.ok(task)
  return compareMetrics(task, state, now)
}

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

test('previews Windows shell commands and detects test runners on later lines', () => {
  const command = powershell + " -Command 'Set-Location calc\r\ngo test ./...'"
  assert.equal(commandPreview(command), 'Set-Location calc')
  assert.equal(isTestCommand(command), true)
  assert.equal(commandPreview(powershell + " -Command 'go test ./...; Write-Host '\\''Done'\\'''"),
    "go test ./...; Write-Host 'Done'")
  assert.equal(commandPreview('pwsh.exe -NoProfile -Command "npm test"'), 'npm test')
  assert.equal(commandPreview('pwsh -Command pytest'), 'pytest')
  assert.equal(commandPreview('powershell -Command "go test ./..."'), 'go test ./...')
  assert.equal(commandPreview('cmd /c "go test ./... && git status"'), 'go test ./... && git status')
  assert.equal(isTestCommand('cmd.exe /d /c "go test ./..."'), true)
  assert.equal(commandPreview("echo powershell -Command 'go test ./...'"), "echo powershell -Command 'go test ./...'")
  assert.equal(isTestCommand(powershell + " -Command 'echo go test'"), false)
})

test('selects completed hook-only test results with their reported error flag', () => {
  const command = 'go test ./...'
  const request = (seq: number, callId: string, command: string) =>
    testEvent(seq, 'ToolRequested', { call_id: callId, tool: 'Bash', input: { command } })
  const failed = testEvent(3, 'ToolCompleted', { call_id: 'first', is_error: true, output_bytes: 4, output_prefix: 'FAIL' })
  const output = 'ok example.com/calc/calc'
  const passed = testEvent(6, 'ToolCompleted', {
    call_id: 'second', is_error: false, output_bytes: output.length, output_prefix: output,
  })
  let state = [taskCreated(1, 'claude'), request(2, 'first', command), failed, request(4, 'second', command),
    request(5, 'git', 'git status')].reduce(project, initialState())
  assert.deepEqual(metricsFor(state).lastTest, { command, exitCode: undefined, isError: true, seq: 3 })
  state = [passed, testEvent(7, 'ToolCompleted', { call_id: 'git', is_error: false, output_bytes: 0 })].reduce(project, state)
  assert.deepEqual(metricsFor(state).lastTest, { command, exitCode: undefined, isError: false, seq: 6 })
})

test('keeps the raw Codex command and uses the numeric exit status', () => {
  const command = powershell + " -Command 'go test ./...\nWrite-Host done'"
  const state = [
    taskCreated(1, 'codex'),
    testEvent(2, 'ToolRequested', { call_id: 'test', tool: 'commandExecution', input: { command } }),
    testEvent(3, 'ToolCompleted', { call_id: 'test', is_error: false, exit_code: 0, output_bytes: 0 }),
  ].reduce(project, initialState())
  assert.deepEqual(metricsFor(state).lastTest, { command, exitCode: 0, isError: false, seq: 3 })
  assert.equal(commandPreview(metricsFor(state).lastTest?.command ?? ''), 'go test ./...')
})

test('reports total input and cache hit on the same basis for both harnesses', () => {
  const codex = { ...testScope, task: 'codex-task', session: 'codex-session' }
  const state = [
    taskCreated(1, 'claude'), taskCreated(2, 'codex', codex),
    testEvent(3, 'UsageReported', { message_id: 'claude-usage', input: 2, cache_read: 27_156, cache_write: 677, output: 40 }),
    testEvent(4, 'UsageReported', { message_id: 'codex-usage', input: 15_579, cache_read: 220_416, cache_write: 0, output: 80 }, codex),
  ].reduce(project, initialState())
  assert.deepEqual(metricsFor(state).tokens, { input: 27_835, output: 40, cacheHitPct: (27_156 / 27_835) * 100 })
  assert.deepEqual(metricsFor(state, codex.task).tokens, { input: 235_995, output: 80, cacheHitPct: (220_416 / 235_995) * 100 })
  assert.equal(totalInputTokens(state.usage), 263_830)
})

test('compares costs only when two finished tasks have a positive reported price', () => {
  const harnesses = ['claude', 'codex', 'acp', 'priced', 'running', 'claude-unpriced']
  const state = harnesses.reduce((state, id, index) => {
    const scope = { ...testScope, task: id, session: id }
    const seq = index * 3 + 1
    const start = testEvent(seq + 1, 'TurnStarted', { prompt: 'Fix calc' }, scope)
    const cost = id === 'claude' ? 0.094 : id === 'priced' ? 0.025 : id === 'acp' ? 0 : undefined
    const active = [taskCreated(seq, id === 'claude-unpriced' ? 'claude' : id, scope), start].reduce(project, state)
    return id === 'running' ? active : project(active, testEvent(seq + 2, 'TurnCompleted', { status: 'ok', cost_usd: cost }, scope))
  }, initialState())
  const results = new Map(harnesses.map((id) => [id, metricsFor(state, id)]))
  assert.equal(results.get('claude')?.shadowUsd, 0.094)
  for (const id of ['codex', 'acp', 'claude-unpriced']) assert.equal(results.get(id)?.shadowUsd, undefined, id)
  const running = results.get('running')
  assert.ok(running)
  results.set('running', { ...running, shadowUsd: 0.01 })
  assert.deepEqual([...bestValue(results)].filter(([, markers]) => markers.includes('lowest cost')).map(([id]) => id), ['priced'])
  results.delete('priced')
  assert.equal([...bestValue(results).values()].some((markers) => markers.includes('lowest cost')), false)
})

test('ticks running duration against the supplied clock and keeps the completed duration', () => {
  const started = testEvent(2, 'TurnStarted', { prompt: 'Fix calc' })
  const start = Date.parse(started.ts)
  const state = [taskCreated(1, 'codex'), started].reduce(project, initialState())
  const task = state.tasks.get(testScope.task)
  assert.ok(task)
  const taskWithZero = { ...task, turns: task.turns.map((turn) => ({ ...turn, duration_ms: 0 })) }
  assert.equal(compareMetrics(taskWithZero, state, start - 1).durationMs, 0)
  assert.equal(compareMetrics(taskWithZero, state, start + 1500).durationMs, 1500)
  assert.equal(compareMetrics(taskWithZero, state, start + 2750).durationMs, 2750)
  const finished = project(state, testEvent(3, 'TurnCompleted', { status: 'ok', duration_ms: 3000 }))
  assert.equal(metricsFor(finished, testScope.task, start + 5000).durationMs, 3000)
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
  assert.equal(active.get('claude')?.lastTest?.exitCode, undefined)
  assert.equal(active.get('claude')?.lastTest?.isError, true)
  assert.equal(active.get('codex')?.status, 'Needs approval')
  assert.deepEqual(active.get('codex')?.tools, { requested: 7, allowed: 3, denied: 1, human: 0, ungated: 2 })
  await engine.advanceBy(20_000)
  assert.equal(bestValue(await fromEvents()).size, 0)
  await engine.advanceBy(10_000)
  const finished = await fromEvents()
  assert.equal(finished.get('claude')?.tools.requested, 11)
  assert.equal(finished.get('claude')?.durationMs, 58_000)
  assert.equal(finished.get('claude')?.shadowUsd, 0.094)
  assert.equal(finished.get('claude')?.lastTest?.exitCode, undefined)
  assert.equal(finished.get('claude')?.lastTest?.isError, false)
  assert.equal(finished.get('codex')?.tools.human, 1)
  assert.equal(finished.get('codex')?.shadowUsd, undefined)
  assert.equal(finished.get('codex')?.lastTest?.exitCode, 0)
  assert.equal(commandPreview(finished.get('codex')?.lastTest?.command ?? ''), 'go test ./...')
  assert.deepEqual(bestValue(finished).get('codex'), ['fewest steps', 'exit 0'])
  assert.deepEqual(bestValue(finished).get('claude'), [])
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
