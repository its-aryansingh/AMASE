import { boolean, optional, shape, string, strings, unsigned } from './guards.ts'
import type { Guard } from './guards.ts'
import { isSnapshot } from './snapshot.ts'
import type { CompareRequest, CompareResult, HarnessInfo, Issue, RewindPerformedData, State } from './types.ts'

export interface CreateTask {
  repo: string
  harness: string
  agent?: string
  model?: string
  prompt: string
  base_ref?: string
  max_usd?: number
}

export interface ApprovalDecision { decision: 'allow' | 'deny'; reason?: string }
export interface RewindRequest { to_turn: number; phase: 'pre' }
export interface AuditResult { ok: boolean; records: number; tip: string; error?: string }

export interface Api {
  harnesses(): Promise<HarnessInfo[]>
  resolveIssue(url: string): Promise<Issue>
  compare(body: CompareRequest): Promise<CompareResult>
  getState(signal?: AbortSignal): Promise<State>
  createTask(body: CreateTask): Promise<{ task_id: string }>
  sendTurn(task: string, body: { prompt: string }): Promise<{ turn: number }>
  interrupt(task: string): Promise<void>
  decide(approval: string, body: ApprovalDecision): Promise<void>
  diff(task: string, turn: number, signal?: AbortSignal): Promise<string>
  rewind(task: string, body: RewindRequest): Promise<RewindPerformedData>
  verify(signal?: AbortSignal): Promise<AuditResult>
}

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly comparison?: CompareResult

  constructor(status: number, code: string, message: string, comparison?: CompareResult) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.comparison = comparison
  }
}

const errorBody = shape<{ error: { code: string; message: string } }>({
  error: shape({ code: string, message: string }),
})
const taskResult = shape<{ task_id: string }>({ task_id: string })
const turnResult = shape<{ turn: number }>({ turn: unsigned })
const audit = shape<AuditResult>({ ok: boolean, records: unsigned, tip: string, error: optional(string) })
const rewindResult = shape<RewindPerformedData>({
  to_ref: string, undo_ref: string, restored: optional(strings), removed: optional(strings),
})

const taskPath = (task: string) => '/api/tasks/' + encodeURIComponent(task)

async function readJSON(response: Response): Promise<unknown> {
  try {
    return await response.json()
  } catch (error) {
    if (error instanceof SyntaxError) return undefined
    throw error
  }
}

export type FetchLike = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>

export function createApi(fetchFn: FetchLike = (input, init) => globalThis.fetch(input, init)): Api {
  async function request(path: string, body?: object, signal?: AbortSignal): Promise<Response> {
    const init: RequestInit = { credentials: 'same-origin', signal }
    if (body !== undefined) {
      init.method = 'POST'
      init.headers = { 'Content-Type': 'application/json', 'X-AMASE-CSRF': '1' }
      init.body = JSON.stringify(body)
    }
    const response = await fetchFn(path, init)
    if (response.ok) return response
    const result = await readJSON(response)
    if (errorBody(result)) throw new ApiError(response.status, result.error.code, result.error.message)
    throw new ApiError(response.status, 'http_error', response.statusText || 'Request failed')
  }

  async function json<T>(path: string, guard: Guard<T>, body?: object, signal?: AbortSignal): Promise<T> {
    const response = await request(path, body, signal)
    const result = await readJSON(response)
    if (guard(result)) return result
    throw new ApiError(response.status, 'invalid_response', 'The server returned an unexpected response.')
  }

  return {
    harnesses: async () => [
      { id: 'claude', label: 'Claude Code', available: true },
      { id: 'codex', label: 'Codex', available: true },
    ],
    resolveIssue: async () => { throw new ApiError(503, 'not_ready', 'Issue resolution is unavailable.') },
    compare: async () => { throw new ApiError(503, 'not_ready', 'Comparison is unavailable.') },
    getState: (signal) => json('/api/state', isSnapshot, undefined, signal),
    createTask: (body) => json('/api/tasks', taskResult, body),
    sendTurn: (task, body) => json(taskPath(task) + '/turns', turnResult, body),
    async interrupt(task) { await request(taskPath(task) + '/interrupt', {}) },
    async decide(approval, body) { await request('/api/approvals/' + encodeURIComponent(approval), body) },
    async diff(task, turn, signal) {
      return (await request(taskPath(task) + '/turns/' + encodeURIComponent(String(turn)) + '/diff', undefined, signal)).text()
    },
    rewind: (task, body) => json(taskPath(task) + '/rewind', rewindResult, body),
    verify: (signal) => json('/api/audit/verify', audit, undefined, signal),
  }
}

export const LiveApi: Api = createApi()
