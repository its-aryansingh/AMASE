import { useId } from 'react'
import type { ReactElement } from 'react'

export function Tooltip({ label, side = 'top', align = 'center', children }: {
  label: string
  side?: 'top' | 'bottom'
  align?: 'center' | 'start' | 'end'
  children: (id: string) => ReactElement
}) {
  const id = useId()
  return (
    <span className="am-tooltip-anchor">
      {children(id)}
      <span role="tooltip" className="am-tooltip" id={id} data-side={side} data-align={align}>{label}</span>
    </span>
  )
}

export function DisabledTooltip({
  reason,
  side = 'top',
  align = 'center',
  children,
}: {
  reason?: string
  side?: 'top' | 'bottom'
  align?: 'center' | 'start' | 'end'
  children: (describedby?: string) => ReactElement
}) {
  if (!reason) return children(undefined)
  return (
    <Tooltip label={reason} side={side} align={align}>
      {(id) => children(id)}
    </Tooltip>
  )
}
