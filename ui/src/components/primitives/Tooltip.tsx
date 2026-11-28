import { useId } from 'react'
import type { ReactElement } from 'react'

export function Tooltip({ label, children }: { label: string; children: (id: string) => ReactElement }) {
  const id = useId()
  return (
    <span className="am-tooltip-anchor">
      {children(id)}
      <span role="tooltip" className="am-tooltip" id={id}>{label}</span>
    </span>
  )
}
