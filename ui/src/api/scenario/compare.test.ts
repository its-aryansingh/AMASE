import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiError } from '../client.ts'
import { issuePrompt } from '../issue.ts'
import { createScenarioEngine } from './engine.ts'

test('submitting the fetched demo issue creates an isolated group with manual approval', async () => {
  const engine = createScenarioEngine('compare')
  const { api } = engine
  const catalog = await api.harnesses()
  assert.equal(catalog.filter((agent) => agent.available).length, 2)
  assert.equal(catalog.find((agent) => agent.id === 'acp')?.reason, 'Arrives in v0.2')
  const [repo] = Object.keys((await api.getState()).repos)
  assert.ok(repo)
  const issue = await api.resolveIssue('https://github.com/owner/repo/issues/99')
  const result = await api.compare({ repo, prompt: issuePrompt(issue), issue,
    harnesses: [{ harness: 'claude' }, { harness: 'codex', model: 'custom' }, { harness: 'devin' }] })
  assert.equal(result.tasks[2]?.error?.code, 'harness_unavailable')
  const ids = result.tasks.flatMap((task) => task.task_id ? [task.task_id] : [])
  assert.equal(ids.length, 2)
  await engine.advanceBy(60_000)
  const state = await api.getState()
  assert.deepEqual(ids.map((id) => state.tasks[id]?.group), [result.group, result.group])
  const [claude, codex] = ids
  assert.ok(claude && codex)
  assert.equal(state.tasks[codex]?.model, 'custom')
  assert.equal(state.tasks[claude]?.issue?.number, 42)
  const pending = Object.values(state.approvals).find((approval) => approval.task === codex && approval.state === 'pending')
  assert.ok(pending)
  await api.decide(pending.id, { decision: 'allow' })
  await engine.advanceBy(10_000)
  assert.match(await api.diff(codex, 1), /TestSumSingleElement/)
  assert.equal((await api.getState()).tasks[codex]?.turns?.[0]?.status, 'ok')
  await assert.rejects(api.compare({ repo, prompt: 'Compare', harnesses: [{ harness: 'devin' }] }),
    (error) => error instanceof ApiError && error.code === 'compare_failed' && error.comparison?.tasks.length === 1)
})
