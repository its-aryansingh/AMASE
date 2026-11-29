import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ApiError } from './api/client.ts'
import type { Api } from './api/client.ts'
import { mapApiError, notReadyMessage } from './api/errors.ts'
import type { ApiAction } from './api/errors.ts'
import { resolveRuntime } from './api/mode.ts'
import type { WorkspaceRuntime } from './api/mode.ts'
import { Spinner } from './components/primitives/Spinner.tsx'
import { Toasts } from './components/primitives/Toasts.tsx'
import type { Toast } from './components/primitives/Toasts.tsx'
import { AppShell } from './components/shell/AppShell.tsx'
import { CommandsDisabledContext } from './components/shell/commandState.ts'
import { UnauthorizedView } from './components/shell/UnauthorizedView.tsx'
import type { Connection } from './state/model.ts'
import { NowContext } from './state/now.tsx'
import { createStore, StoreContext } from './state/store.ts'

const KitchenSink = import.meta.env.DEV ? lazy(() => import('./components/dev/KitchenSink.tsx')) : null
type Startup =
  | { status: 'loading' }
  | { status: 'error' }
  | { status: 'unauthorized' }
  | { status: 'ready'; runtime: WorkspaceRuntime }

function isAbortError(error: unknown): boolean {
  return error instanceof Error && error.name === 'AbortError'
}

function Workspace({ runtime, onUnauthorized }: { runtime: WorkspaceRuntime; onUnauthorized: () => void }) {
  const { feed, api, demo, snapshot } = runtime
  const [store] = useState(() => createStore(snapshot))
  const [retryVersion, setRetryVersion] = useState(0)
  const [helloVersion, setHelloVersion] = useState(0)
  const [commandsNotReady, setCommandsNotReady] = useState(false)
  const [toasts, setToasts] = useState<Toast[]>([])
  const toastSeq = useRef(0)
  const toastTimers = useRef(new Map<string, ReturnType<typeof setTimeout>>())

  const dismissToast = useCallback((id: string) => {
    const timer = toastTimers.current.get(id)
    if (timer !== undefined) {
      clearTimeout(timer)
      toastTimers.current.delete(id)
    }
    setToasts((current) => current.filter((item) => item.id !== id))
  }, [])

  const pushToast = useCallback((message: string) => {
    const id = String(++toastSeq.current)
    setToasts((current) => {
      const existing = current.find((item) => item.message === message)
      if (existing) {
        const oldTimer = toastTimers.current.get(existing.id)
        if (oldTimer !== undefined) {
          clearTimeout(oldTimer)
          toastTimers.current.delete(existing.id)
        }
      }
      const next = current.filter((item) => item.message !== message).slice(-3)
      return [...next, { id, message, tone: 'deny', urgent: true }]
    })
    const timer = setTimeout(() => dismissToast(id), 7000)
    toastTimers.current.set(id, timer)
  }, [dismissToast])

  useEffect(() => {
    const timers = toastTimers.current
    return () => {
      timers.forEach((timer) => clearTimeout(timer))
      timers.clear()
    }
  }, [])

  const guardedApi = useMemo<Api>(() => {
    async function guardRead<T>(fn: () => Promise<T>): Promise<T> {
      try {
        return await fn()
      } catch (error: unknown) {
        if (!isAbortError(error) && error instanceof ApiError && error.status === 401) {
          onUnauthorized()
        }
        throw error
      }
    }

    async function guardCommand<T>(action: ApiAction, fn: () => Promise<T>, fallback: string): Promise<T> {
      try {
        const result = await fn()
        setCommandsNotReady(false)
        return result
      } catch (error: unknown) {
        if (isAbortError(error)) throw error
        const mapped = mapApiError(error, action, fallback)
        if (mapped.unauthorized) {
          onUnauthorized()
        } else {
          if (mapped.notReady) setCommandsNotReady(true)
          pushToast(mapped.message)
        }
        throw error
      }
    }

    return {
      harnesses: () => guardRead(() => api.harnesses()),
      resolveIssue: (url) => guardRead(() => api.resolveIssue(url)),
      compare: (body) => guardRead(() => api.compare(body)),
      getState: (signal) => guardRead(() => api.getState(signal)),
      verify: (signal) => guardRead(() => api.verify(signal)),
      diff: (task, turn, signal) => guardRead(() => api.diff(task, turn, signal)),
      createTask: (body) => guardCommand('createTask', () => api.createTask(body), 'Could not create the task. Try again.'),
      sendTurn: (task, body) => guardCommand('sendTurn', () => api.sendTurn(task, body), 'Could not send the turn. Try again.'),
      interrupt: (task) => guardCommand('interrupt', () => api.interrupt(task), 'Could not interrupt the turn. Try again.'),
      decide: (approval, body) => guardCommand('decide', () => api.decide(approval, body), 'Could not submit the approval decision. Try again.'),
      rewind: (task, body) => guardCommand('rewind', () => api.rewind(task, body), 'The rewind could not be completed.'),
    }
  }, [api, onUnauthorized, pushToast])

  const retry = useCallback(() => setRetryVersion((version) => version + 1), [])
  useEffect(() => {
    let prevStatus: Connection['status'] = 'connecting'
    let seenHello = false
    return feed.subscribe((update) => {
      if (update.kind === 'connection') {
        const next = update.connection.status
        if (
          (next === 'replaying' || next === 'online') &&
          (prevStatus === 'connecting' || prevStatus === 'retrying' || prevStatus === 'failed')
        ) {
          setCommandsNotReady(false)
          if (seenHello) setHelloVersion((value) => value + 1)
          seenHello = true
        }
        prevStatus = next
      }
      store.enqueue(update)
    }, retryVersion ? store.getSnapshot().lastSeq : 0)
  }, [feed, store, retryVersion])

  return (
    <StoreContext value={store}>
      <NowContext value={runtime.now}>
        <CommandsDisabledContext value={commandsNotReady ? notReadyMessage : undefined}>
          <AppShell api={guardedApi} demo={demo} startInCompare={runtime.scenario === 'compare'}
            retry={retry} retryVersion={retryVersion} helloVersion={helloVersion} />
          <Toasts items={toasts} onDismiss={dismissToast} />
        </CommandsDisabledContext>
      </NowContext>
    </StoreContext>
  )
}

function StartupView() {
  const [startup, setStartup] = useState<Startup>({ status: 'loading' })
  const [attempt, setAttempt] = useState(0)
  const retryAuth = useCallback(() => {
    setStartup({ status: 'loading' })
    setAttempt((value) => value + 1)
  }, [])
  const handleUnauthorized = useCallback(() => {
    setStartup({ status: 'unauthorized' })
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void resolveRuntime(new URLSearchParams(location.search), import.meta.env.DEV, controller.signal).then(
      (runtime) => {
        if (controller.signal.aborted) return
        setStartup(runtime.auth === 'unauthorized' ? { status: 'unauthorized' } : { status: 'ready', runtime })
      },
      () => { if (!controller.signal.aborted) setStartup({ status: 'error' }) },
    )
    return () => controller.abort()
  }, [attempt])

  if (startup.status === 'ready') return <Workspace runtime={startup.runtime} onUnauthorized={handleUnauthorized} />
  if (startup.status === 'unauthorized') return <UnauthorizedView onRetry={retryAuth} />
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
