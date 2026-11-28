import type { ComponentProps } from 'react'
import { cn } from '../../lib/cn.ts'

interface ButtonProps extends ComponentProps<'button'> {
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger'
  size?: 'sm' | 'md'
}

export function Button({ variant = 'secondary', size = 'md', type = 'button', className, ...props }: ButtonProps) {
  return <button {...props} type={type} className={cn('am-button', className)} data-variant={variant} data-size={size} />
}
