import { useContext } from 'react'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { DisabledTooltip } from '../primitives/Tooltip.tsx'
import { useCommandsDisabledReason } from '../shell/commandState.ts'
import { TurnControlsContext } from './turnControls.ts'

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
