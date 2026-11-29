import { positive, shape, string } from './guards.ts'
import type { Issue, IssueRef } from './types.ts'

const pattern = /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/issues\/\d+$/
export const isIssueUrl = (value: unknown): value is string =>
  typeof value === 'string' && pattern.test(value) && value === value.trim()

const fields = { url: isIssueUrl, repo: string, number: positive, title: string }
export const isIssueRef = shape<IssueRef>(fields)
export const isIssue = shape<Issue>({ ...fields, body: string })

export function issuePrompt(issue: Issue): string {
  return `Resolve GitHub issue #${issue.number}: ${issue.title}\n\n${issue.body}\n\nSource: ${issue.url}`
}
