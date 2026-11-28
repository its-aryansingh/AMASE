import { useId } from 'react'
import type { ComponentProps, ReactNode } from 'react'
import { cn } from '../../lib/cn.ts'

type BoundProps<Tag extends 'input' | 'textarea' | 'select'> =
  Omit<ComponentProps<Tag>, 'id' | 'aria-invalid' | 'aria-describedby'>

type FieldProps = {
  id?: string
  label: string
  hint?: string
  error?: string
  className?: string
} & (
  | { as?: 'input'; control?: BoundProps<'input'> }
  | { as: 'textarea'; control?: BoundProps<'textarea'> }
  | { as: 'select'; control?: BoundProps<'select'>; children: ReactNode }
)

export function Field(props: FieldProps) {
  const generated = useId()
  const id = props.id ?? generated
  const hintId = props.hint ? id + '-hint' : undefined
  const errorId = props.error ? id + '-error' : undefined
  const common = {
    id, 'aria-describedby': [errorId, hintId].filter(Boolean).join(' ') || undefined,
    'aria-invalid': props.error ? true : undefined,
    className: cn('am-field-control', props.control?.className),
  }

  let control: ReactNode
  switch (props.as) {
    case 'select': control = <select {...props.control} {...common}>{props.children}</select>; break
    case 'textarea': control = <textarea {...props.control} {...common} />; break
    default: control = <input {...props.control} {...common} />
  }

  return (
    <div className={cn('am-field', props.className)}>
      <label className="font-medium" htmlFor={id}>{props.label}</label>
      {control}
      {props.error && <p className="text-xs text-deny" id={errorId}>{props.error}</p>}
      {props.hint && <p className="text-xs text-fg-2" id={hintId}>{props.hint}</p>}
    </div>
  )
}
