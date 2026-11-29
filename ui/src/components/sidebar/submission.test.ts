import assert from 'node:assert/strict'
import { test } from 'node:test'
import { isIssueUrl, issuePrompt } from '../../api/issue.ts'
import { demoHarnesses, resolveDemoIssue } from '../../api/scenario/compare.ts'
import { buildSubmission, harnessKey } from './submission.ts'

const issue = resolveDemoIssue('https://github.com/owner/repo/issues/123')
const claude = harnessKey('claude')
const codex = harnessKey('codex')
const base = { repo: 'demo', prompt: '  Fix Sum  ', budget: '0.3', models: { [codex]: ' review-model ' } }

test('a single available harness uses the existing task route', () => {
  assert.deepEqual(buildSubmission({ ...base, selected: [codex, harnessKey('acp', 'gemini')] }, demoHarnesses), {
    kind: 'single', body: { repo: 'demo', prompt: 'Fix Sum', harness: 'codex', agent: undefined, model: 'review-model', max_usd: 0.3 },
  })
  assert.equal(buildSubmission({ ...base, selected: [harnessKey('devin')] }, demoHarnesses), undefined)
  assert.equal(buildSubmission({ ...base, budget: '-1', selected: [codex] }, demoHarnesses), undefined)
})

test('multi-agent submission carries one shared prompt and an issue reference', () => {
  const { body: _body, ...ref } = issue
  assert.deepEqual(buildSubmission({ ...base, issue, selected: [codex, claude] }, demoHarnesses), {
    kind: 'compare', body: {
      repo: 'demo', prompt: 'Fix Sum', max_usd: 0.3, issue: ref,
      harnesses: [{ harness: 'claude', agent: undefined, model: undefined }, { harness: 'codex', agent: undefined, model: 'review-model' }],
    },
  })
})

test('issue links require the GitHub issues path and prefill a source link', () => {
  assert.equal(isIssueUrl('https://github.com/a.b/c-d_e/issues/12'), true)
  for (const url of ['http://github.com/a/b/issues/1', 'https://github.com.evil/a/b/issues/1',
    'https://github.com/a/b/pull/1', 'https://github.com/a/b/issues/1?query', 'https://github.com/a/b/issues/1\n']) {
    assert.equal(isIssueUrl(url), false, url)
  }
  assert.equal(issuePrompt(issue), `Resolve GitHub issue #42: Sum skips the first element\n\n${issue.body}\n\nSource: ${issue.url}`)
})
