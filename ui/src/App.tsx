import { lazy, Suspense, useCallback, useEffect, useState } from 'react'
import { resolveRuntime } from './api/mode.ts'
import type { Runtime } from './api/mode.ts'
import { Spinner } from './components/primitives/Spinner.tsx'
import { AppShell } from './components/shell/AppShell.tsx'
import { NowContext } from './state/now.tsx'
import { createStore, StoreContext } from './state/store.ts'

const KitchenSink = import.meta.env.DEV ? lazy(() => import('./components/dev/KitchenSink.tsx')) : null
type Startup = { status: 'loading' } | { status: 'error' } | { status: 'ready'; runtime: Runtime }

function Workspace({ runtime }: { runtime: Runtime }) {
  const { feed, api, demo, snapshot } = runtime
  const [store] = useState(() => createStore(snapshot))
  const [retryVersion, setRetryVersion] = useState(0)
  const retry = useCallback(() => setRetryVersion((version) => version + 1), [])
  useEffect(() => feed.subscribe(store.enqueue, retryVersion ? store.getSnapshot().lastSeq : 0), [feed, store, retryVersion])

  return (
    <StoreContext value={store}>
      <NowContext value={runtime.now}>
        <AppShell api={api} demo={demo} retry={retry} retryVersion={retryVersion} />
      </NowContext>
    </StoreContext>
  )
}

function StartupView() {
  const [startup, setStartup] = useState<Startup>({ status: 'loading' })
  useEffect(() => {
    const controller = new AbortController()
    void resolveRuntime(new URLSearchParams(location.search), import.meta.env.DEV, controller.signal).then(
      (runtime) => { if (!controller.signal.aborted) setStartup({ status: 'ready', runtime }) },
      () => { if (!controller.signal.aborted) setStartup({ status: 'error' }) },
    )
    return () => controller.abort()
  }, [])

  if (startup.status === 'ready') return <Workspace runtime={startup.runtime} />
  return (
    <main className="grid min-h-dvh place-items-center p-6">
      {startup.status === 'error'
        ? <p role="status" className="text-deny">The workspace could not start. Reload the page to try again.</p>
        : <Spinner label="Opening workspace…" />}
    </main>
  )
}

export default function App() {
  if (KitchenSink && new URLSearchParams(location.search).get('view') === 'kitchen-sink') {
    return <Suspense fallback={<main className="p-6"><Spinner label="Opening the component gallery…" /></main>}><KitchenSink /></Suspense>
  }
  return <StartupView />
}
