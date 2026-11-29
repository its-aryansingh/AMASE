import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { ApiError } from '../../api/client.ts'
import type { Api } from '../../api/client.ts'
import { registerKey } from '../../lib/keys.ts'
import type { ProjectedTask, ProjectedTurn } from '../../state/model.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'

interface TurnControls {
  running?: ProjectedTurn
  interrupt: () => void
  interrupting: boolean
  interruptError?: string
}

export const TurnControlsContext = createContext<TurnControls | undefined>(undefined)

export function useTurnControls(api: Api, task: ProjectedTask): TurnControls {
  const last = task.turns.at(-1)
  const running = last?.status === 'running' ? last : undefined
  const latest = running ? JSON.stringify([running.session, running.n]) : undefined
  const inFlight = useRef<string | undefined>(undefined)
  const [request, setRequest] = useState<{ turn: string; error?: string }>()
  const interrupting = latest !== undefined && request?.turn === latest && request.error === undefined
  const interruptError = request?.turn === latest ? request?.error : undefined

  const interrupt = useCallback(() => {
    if (latest === undefined || inFlight.current === latest) return
    inFlight.current = latest
    setRequest({ turn: latest })
    void api.interrupt(task.id).catch((error: unknown) => {
      if (inFlight.current !== latest) return
      inFlight.current = undefined
      setRequest({
        turn: latest,
        error: error instanceof ApiError ? error.message : 'Could not interrupt the turn. Try again.',
      })
    })
  }, [api, latest, task.id])

  useEffect(() => registerKey('i', interrupt, { when: () => !!running && !interrupting }), [interrupt, running, interrupting])

  return useMemo(() => ({ running, interrupt, interrupting, interruptError }), [running, interrupt, interrupting, interruptError])
}

export function InterruptButton({ size = 'md' }: { size?: 'sm' | 'md' }) {
  const controls = useContext(TurnControlsContext)
  if (!controls?.running) return null
  return (
    <Button onClick={controls.interrupt} size={size} disabled={controls.interrupting} aria-keyshortcuts="i">
      <Icon name="stop" />{controls.interrupting ? 'Interrupting…' : 'Interrupt'}<Kbd>i</Kbd>
    </Button>
  )
}
