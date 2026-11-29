import { cn } from '../../lib/cn.ts'
import { glyphs } from './icons.ts'
import type { IconName } from './icons.ts'

export type { IconName }

export function Icon({ name, size = 16, className }: { name: IconName; size?: 16 | 20; className?: string }) {
  return (
    <svg
      aria-hidden="true" focusable="false" className={cn('shrink-0', className)} width={size} height={size}
      viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5"
      strokeLinecap="round" strokeLinejoin="round"
    >
      <path d={glyphs[name]} vectorEffect="non-scaling-stroke" />
    </svg>
  )
}
