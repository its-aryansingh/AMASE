export type Harness = 'claude' | 'codex' | 'acp'
export type TaskState = 'working' | 'approval' | 'green' | 'signal'

export interface Task {
  id: string
  title: string
  harness: Harness
  state: TaskState
  branch: string
  updated: string
}

export interface ToolCard {
  id: string
  tool: string
  path: string
  category: string
  verdict: 'allow' | 'deny' | 'pending'
  ruleIds: string[]
}

export interface TimelineItem {
  id: string
  kind: 'text' | 'tool' | 'approval' | 'marker'
  turn: number
  at: string
  text?: string
  tool?: ToolCard
  marker?: 'pin' | 'compact' | 'governor'
}
