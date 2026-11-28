import type { ComponentProps } from 'react'
import { cn } from '../../lib/cn.ts'

export const chipTones = ['neutral', 'ok', 'deny', 'warn', 'info', 'signal', 'pin'] as const
export type ChipTone = typeof chipTones[number]

export function Chip({ tone = 'neutral', className, ...props }: ComponentProps<'span'> & { tone?: ChipTone }) {
  return <span {...props} className={cn('am-chip', className)} data-tone={tone} />
}
