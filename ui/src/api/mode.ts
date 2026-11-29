import { LiveApi } from './client.ts'
import type { Api } from './client.ts'
import { LiveFeed } from './feed.ts'
import type { Feed } from './feed.ts'
import type { ScenarioName } from './scenario/engine.ts'
import type { State } from './types.ts'

export interface Runtime {
  api: Api
  feed: Feed
  demo: boolean
  snapshot?: State
  now: () => number
}

async function demo(name: ScenarioName): Promise<Runtime> {
  const { createScenarioEngine } = await import('./scenario/engine.ts')
  const { api, feed, virtualTime } = createScenarioEngine(name)
  return { api, feed, demo: true, now: virtualTime }
}

export async function resolveRuntime(query: URLSearchParams, development: boolean, signal: AbortSignal): Promise<Runtime> {
  const name = query.get('demo')
  if (name === 'two-agents' || name === 'recovery' || name === 'empty' || name === 'stress') {
    signal.throwIfAborted()
    return demo(name)
  }

  const probe = AbortSignal.any([signal, AbortSignal.timeout(900)])
  const snapshot = await LiveApi.getState(probe).catch(() => undefined)
  signal.throwIfAborted()
  if (!snapshot && development) return demo('two-agents')
  return { api: LiveApi, feed: LiveFeed, demo: false, snapshot, now: Date.now }
}
