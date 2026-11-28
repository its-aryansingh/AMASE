import type { ComponentProps } from 'react'
import { cn } from '../../lib/cn.ts'

export function Kbd({ className, ...props }: ComponentProps<'kbd'>) {
  return <kbd {...props} className={cn('am-kbd', className)} />
}
