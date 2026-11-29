import { createContext, useContext, useMemo, useSyncExternalStore } from 'react'
import type { FeedUpdate } from '../api/feed.ts'
import type { State } from '../api/types.ts'
import { initialState, project } from './projection.ts'
import type { AppState, ProjectedTask } from './model.ts'

function snapshotSummary(snapshot: State) {
  const tasks = new Map<string, ProjectedTask>()
  for (const [id, task] of Object.entries(snapshot.tasks)) {
    tasks.set(id, { ...task, turns: (task.turns ?? []).map((turn) => ({ ...turn, signal: false })) })
  }
  return {
    daemon: snapshot.daemon, usage: snapshot.usage, tasks,
    signalCount: [...tasks.values()].reduce((total, task) => total + task.signals, 0),
    repos: new Map(Object.entries(snapshot.repos)),
    approvals: new Map(Object.entries(snapshot.approvals)),
  }
}

export function createStore(snapshot?: State) {
  let state = initialState()
  let summary = snapshot && snapshot.last_seq > 0 ? snapshotSummary(snapshot) : undefined
  let visible = summary ? { ...state, ...summary } : state
  let frame: number | undefined
  const listeners = new Set<() => void>()
  const pending: FeedUpdate[] = []

  function flush() {
    frame = undefined
    const before = state
    for (const update of pending.splice(0)) {
      state = update.kind === 'event'
        ? project(state, update.event)
        : { ...state, connection: update.connection }
    }
    if (before === state) return

    // Replay starts at zero and owns the projection. The snapshot can supply
    // first paint without applying usage or approvals twice.
    if (state.lastSeq >= (snapshot?.last_seq ?? 0) || state.connection.status === 'online') summary = undefined
    visible = summary ? { ...state, ...summary } : state
    listeners.forEach((listener) => listener())
  }

  return {
    getSnapshot: () => visible,
    subscribe(listener: () => void) {
      listeners.add(listener)
      return () => { listeners.delete(listener) }
    },
    enqueue(update: FeedUpdate) {
      pending.push(update)
      frame ??= requestAnimationFrame(flush)
    },
  }
}

export type AppStore = ReturnType<typeof createStore>
export const StoreContext = createContext<AppStore | null>(null)

export function useStore<T>(selector: (state: AppState) => T): T {
  const store = useContext(StoreContext)
  if (!store) throw new Error('A store provider is required')

  const getSelectedSnapshot = useMemo(() => {
    let cached: { state: AppState; selection: T } | undefined
    return () => {
      const state = store.getSnapshot()
      if (cached?.state !== state) cached = { state, selection: selector(state) }
      return cached.selection
    }
  }, [store, selector])

  return useSyncExternalStore(store.subscribe, getSelectedSnapshot)
}
