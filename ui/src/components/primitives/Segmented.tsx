import { useId } from 'react'
import { cn } from '../../lib/cn.ts'

interface Segment<Value extends string> { value: Value; label: string; disabled?: boolean }

interface SegmentedProps<Value extends string> {
  label: string
  value: Value
  options: readonly Segment<Value>[]
  onChange: (value: Value) => void
  className?: string
}

export function Segmented<Value extends string>({ label, value, options, onChange, className }: SegmentedProps<Value>) {
  const name = useId()

  return (
    <fieldset className={cn('am-segmented', className)}>
      <legend className="sr-only">{label}</legend>
      {options.map((option, index) => {
        const id = name + '-' + index
        return (
          <div key={option.value}>
            <input
              id={id} name={name} type="radio" value={option.value} disabled={option.disabled}
              checked={option.value === value} onChange={() => onChange(option.value)} className="sr-only"
            />
            <label className="am-segment" htmlFor={id}>{option.label}</label>
          </div>
        )
      })}
    </fieldset>
  )
}
