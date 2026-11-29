import { ApiError } from '../client.ts'
import { isIssueUrl } from '../issue.ts'
import type { CompareRequest, CompareResult, HarnessInfo, Issue } from '../types.ts'
import type { ScenarioWorkspace, TurnScope } from './workspace.ts'

export const demoHarnesses: readonly HarnessInfo[] = [
  { id: 'claude', label: 'Claude Code', available: true, version: '2.1.0' },
  { id: 'codex', label: 'Codex', available: true, version: '0.130.0' },
  { id: 'acp', agent: 'gemini', label: 'Gemini (ACP)', available: false, reason: 'Arrives in v0.2' },
  { id: 'devin', label: 'Devin', available: false, reason: 'Arrives in v0.2' },
]

export function resolveDemoIssue(url: string): Issue {
  if (!isIssueUrl(url)) throw new ApiError(400, 'invalid_request', 'Paste a link like https://github.com/owner/repo/issues/123')
  return {
    url: 'https://github.com/its-aryansingh/amase-demo/issues/42',
    repo: 'its-aryansingh/amase-demo', number: 42, title: 'Sum skips the first element',
    body: 'Sum starts at index 1, so it ignores the first element. Include every element and add a regression test for a single-item slice.',
  }
}

export async function runDemoComparison(
  workspace: ScenarioWorkspace, { harnesses, ...spec }: CompareRequest,
  start: (scope: TurnScope) => void,
): Promise<CompareResult> {
  if (!spec.prompt.trim() || harnesses.length < 1 || harnesses.length > 4 ||
      new Set(harnesses.map(({ harness, agent }) => JSON.stringify([harness, agent || '']))).size !== harnesses.length) {
    throw new ApiError(400, 'invalid_request', 'Provide a prompt and one to four distinct agents.')
  }
  const result: CompareResult = { group: workspace.makeId('grp'), tasks: [] }
  for (const entry of harnesses) {
    const { harness, agent } = entry
    try {
      if (!demoHarnesses.some((option) => option.id === harness && option.agent === agent && option.available)) {
        throw new ApiError(400, 'harness_unavailable', 'The agent is unavailable.')
      }
      const model = entry.model ?? (harness === 'claude' ? 'claude-sonnet-4-6' : 'gpt-6.2-sol')
      const task_id = await workspace.create({ ...spec, ...entry, model, group: result.group })
      start(await workspace.startTurn(task_id, spec.prompt))
      result.tasks.push({ harness, agent, task_id })
    } catch (error: unknown) {
      if (!(error instanceof ApiError)) throw error
      result.tasks.push({ harness, agent, error: { code: error.code, message: error.message } })
    }
  }
  if (!result.tasks.some((task) => task.task_id)) {
    throw new ApiError(400, 'compare_failed', 'No agents could be started.', result)
  }
  return result
}
