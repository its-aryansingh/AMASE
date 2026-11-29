import { ApiError, LiveApi } from './client.ts'
import type { Api } from './client.ts'
import { LiveFeed } from './feed.ts'
import type { Feed } from './feed.ts'
import type { ScenarioName } from './scenario/engine.ts'
import type { State } from './types.ts'

export type WorkspaceRuntime = {
  auth: 'authorized'
  api: Api
  feed: Feed
  demo: boolean
  scenario?: ScenarioName
  snapshot?: State
  now: () => number
}

export type Runtime = { auth: 'unauthorized' } | WorkspaceRuntime

async function demo(name: ScenarioName): Promise<WorkspaceRuntime> {
  const { createScenarioEngine } = await import('./scenario/engine.ts')
  const { api, feed, virtualTime } = createScenarioEngine(name)
  return { auth: 'authorized', api, feed, demo: true, scenario: name, now: virtualTime }
}

export async function resolveRuntime(
  query: URLSearchParams,
  development: boolean,
  signal: AbortSignal,
  deps: { api?: Api; feed?: Feed } = {},
): Promise<Runtime> {
  const name = query.get('demo')
  if (name === 'two-agents' || name === 'recovery' || name === 'empty' || name === 'stress' || name === 'compare') {
    signal.throwIfAborted()
    return demo(name)
  }

  const api = deps.api ?? LiveApi
  const feed = deps.feed ?? LiveFeed
  const probe = AbortSignal.any([signal, AbortSignal.timeout(900)])
  try {
    const snapshot = await api.getState(probe)
    signal.throwIfAborted()
    return { auth: 'authorized', api, feed, demo: false, snapshot, now: Date.now }
  } catch (error: unknown) {
    signal.throwIfAborted()
    if (error instanceof ApiError && error.status === 401) {
      return { auth: 'unauthorized' }
    }
    if (development) return demo('two-agents')
    return { auth: 'authorized', api, feed, demo: false, snapshot: undefined, now: Date.now }
  }
}
