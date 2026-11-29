import { array, boolean, dictionary, nullable, number, optional, shape, string, strings, timestamp, unsigned } from './guards.ts'
import type { Approval, Daemon, State, Task, Turn, Usage } from './types.ts'
import { isIssueRef } from './issue.ts'

const usage = shape<Usage>({ input: unsigned, output: unsigned, cache_read: unsigned, cache_write: unsigned, cost_usd: number })
const daemon = shape<Daemon>({ started_seq: unsigned, version: string, prev_shutdown: string, running: boolean })
const turn = shape<Turn>({
  n: unsigned, session: string, status: string, prompt: string,
  stop_reason: optional(string), cost_usd: optional(number), checkpoints: optional(dictionary(string)),
})
const task = shape<Task>({
  group: optional(string), issue: optional(isIssueRef),
  id: string, repo_id: string, harness: string, agent: optional(string), base_ref: string, prompt: string,
  worktree: optional(string), branch: optional(string), session: optional(string), provider_id: optional(string),
  model: optional(string), removed: optional(boolean), turns: nullable(array(turn)), usage, signals: unsigned,
})
const approval = shape<Approval>({
  id: string, call_id: string, task: string, session: string, turn: unsigned, tool: string,
  command: optional(string), rules: optional(strings), reason: optional(string), deadline: timestamp,
  state: string, by: optional(string),
})

export const isSnapshot = shape<State>({
  last_seq: unsigned, daemon, repos: dictionary(string), tasks: dictionary(task), approvals: dictionary(approval), usage,
})
