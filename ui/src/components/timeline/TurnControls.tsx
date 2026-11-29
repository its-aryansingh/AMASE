import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { registerKey } from '../../lib/keys.ts'
import type { ProjectedTask, ProjectedTurn } from '../../state/model.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { DisabledTooltip } from '../primitives/Tooltip.tsx'
import { useCommandsDisabledReason } from '../shell/commandState.ts'

interface TurnControls {
  running?: ProjectedTurn
  interrupt: () => void
  interrupting: boolean
}

export const TurnControlsContext = createContext<TurnControls | undefined>(undefined)

export function useTurnControls(api: Api, task: ProjectedTask, shortcuts = true): TurnControls {
  const last = task.turns.at(-1)
  const running = last?.status === 'running' ? last : undefined
  const latest = running ? JSON.stringify([running.session, running.n]) : undefined
  const inFlight = useRef<string | undefined>(undefined)
  const [requestedTurn, setRequestedTurn] = useState<string>()
  const interrupting = latest !== undefined && requestedTurn === latest
  const notReadyReason = useCommandsDisabledReason()

  const interrupt = useCallback(() => {
    if (latest === undefined || inFlight.current === latest || notReadyReason) return
    inFlight.current = latest
    setRequestedTurn(latest)
    void api.interrupt(task.id).catch(() => {
      if (inFlight.current !== latest) return
      inFlight.current = undefined
      setRequestedTurn(undefined)
    })
  }, [api, latest, notReadyReason, task.id])

  useEffect(() => {
    if (shortcuts) return registerKey('i', interrupt, { when: () => !!running && !interrupting && !notReadyReason })
  }, [interrupt, running, interrupting, notReadyReason, shortcuts])

  return useMemo(() => ({ running, interrupt, interrupting }), [running, interrupt, interrupting])
}

export function InterruptButton({ size = 'md' }: { size?: 'sm' | 'md' }) {
  const controls = useContext(TurnControlsContext)
  const notReadyReason = useCommandsDisabledReason()
  if (!controls?.running) return null
  return (
    <DisabledTooltip reason={notReadyReason} align="end">
      {(describedby) => (
        <Button onClick={controls.interrupt} size={size} disabled={controls.interrupting || Boolean(notReadyReason)}
          aria-keyshortcuts="i" aria-describedby={describedby} title={notReadyReason}>
          <Icon name="stop" />{controls.interrupting ? 'Interrupting…' : 'Interrupt'}<Kbd>i</Kbd>
        </Button>
      )}
    </DisabledTooltip>
  )
}
