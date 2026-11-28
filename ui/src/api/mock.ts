import type { Task, TimelineItem } from './types'

export const mockTasks: Task[] = [
  { id: 'task-claude', title: 'Add retry backoff', harness: 'claude', state: 'working', branch: 'feature/retry', updated: 'now' },
  { id: 'task-codex', title: 'Fix auth smoke test', harness: 'codex', state: 'approval', branch: 'fix/auth-smoke', updated: '2m' },
  { id: 'task-acp', title: 'Review diff coverage', harness: 'acp', state: 'green', branch: 'review/coverage', updated: '8m' },
]

export const mockTimeline: TimelineItem[] = [
  { id: 'm-1', kind: 'text', turn: 1, at: '10:42:08', text: 'I found the retry path and am tracing the provider timeout handling.' },
  { id: 'm-2', kind: 'tool', turn: 1, at: '10:42:11', tool: { id: 'tool-1', tool: 'Read', path: 'internal/client/retry.go', category: 'read', verdict: 'allow', ruleIds: ['R-READ'] } },
  { id: 'm-3', kind: 'marker', turn: 1, at: '10:42:14', marker: 'pin', text: 'Constraint pin active' },
  { id: 'm-4', kind: 'text', turn: 2, at: '10:42:19', text: 'The backoff should use the existing deterministic policy. I am updating the test first.' },
  { id: 'm-5', kind: 'tool', turn: 2, at: '10:42:22', tool: { id: 'tool-2', tool: 'Bash', path: 'go test ./internal/client', category: 'process', verdict: 'allow', ruleIds: ['R-SHELL', 'R-NET'] } },
  { id: 'm-6', kind: 'approval', turn: 2, at: '10:42:27', text: 'Edit two files and run the focused test suite?' },
]
