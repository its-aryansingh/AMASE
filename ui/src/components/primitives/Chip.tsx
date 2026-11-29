import type { ComponentProps } from 'react'
import { cn } from '../../lib/cn.ts'
import type { ChipTone } from './chipTones.ts'

export type { ChipTone }

export function Chip({ tone = 'neutral', className, ...props }: ComponentProps<'span'> & { tone?: ChipTone }) {
  return <span {...props} className={cn('am-chip', className)} data-tone={tone} />
}
