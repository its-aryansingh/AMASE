import type { CreateTask } from '../../api/client.ts'
import type { CompareRequest, HarnessInfo, IssueRef } from '../../api/types.ts'

export const harnessKey = (id: string, agent?: string) => JSON.stringify([id, agent || ''])

export interface TaskFormState {
  repo?: string
  prompt: string
  selected: readonly string[]
  models: Readonly<Record<string, string>>
  budget: string
  issue?: IssueRef
}

export function selectedHarnesses(options: readonly HarnessInfo[], keys: readonly string[]) {
  return options.filter(({ id, agent, available }) => available && keys.includes(harnessKey(id, agent))).slice(0, 4)
}

type Submission = { kind: 'single'; body: CreateTask } | { kind: 'compare'; body: CompareRequest }

export function buildSubmission(form: TaskFormState, options: readonly HarnessInfo[]): Submission | undefined {
  const prompt = form.prompt.trim()
  const repo = form.repo
  const max_usd = form.budget.trim() === '' ? undefined : Number(form.budget)
  if (!repo || !prompt || (max_usd !== undefined && (!Number.isFinite(max_usd) || max_usd < 0))) return
  const harnesses = selectedHarnesses(options, form.selected).map(({ id, agent }) => ({
    harness: id, agent, model: form.models[harnessKey(id, agent)]?.trim() || undefined,
  }))
  const first = harnesses[0]
  if (!first) return
  const shared = { repo, prompt, max_usd }
  if (harnesses.length === 1) return { kind: 'single', body: { ...shared, ...first } }
  const issue = form.issue && { url: form.issue.url, repo: form.issue.repo, number: form.issue.number, title: form.issue.title }
  return { kind: 'compare', body: { ...shared, harnesses, issue } }
}
