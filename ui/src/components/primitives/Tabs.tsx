import { useId, useRef } from 'react'
import type { KeyboardEvent, ReactNode } from 'react'
import { cn } from '../../lib/cn.ts'

interface Tab<Value extends string> {
  value: Value
  label: ReactNode
  content: ReactNode
}

interface TabsProps<Value extends string> {
  label: string
  value: Value
  onChange: (value: Value) => void
  items: readonly Tab<Value>[]
  className?: string
}

export function Tabs<Value extends string>({ label, value, onChange, items, className }: TabsProps<Value>) {
  const base = useId()
  const buttons = useRef(new Map<Value, HTMLButtonElement>())
  const first = items[0]
  const active = items.some((item) => item.value === value) ? value : first?.value
  if (!first) return null

  function navigate(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    let nextIndex: number
    switch (event.key) {
      case 'ArrowLeft': nextIndex = (index + items.length - 1) % items.length; break
      case 'ArrowRight': nextIndex = (index + 1) % items.length; break
      case 'Home': nextIndex = 0; break
      case 'End': nextIndex = items.length - 1; break
      default: return
    }
    const next = items[nextIndex]
    if (!next) return
    event.preventDefault()
    onChange(next.value)
    buttons.current.get(next.value)?.focus()
  }

  return (
    <div className={className}>
      <div role="tablist" aria-label={label} className="am-tablist">
        {items.map((tab, index) => (
          <button
            key={tab.value} type="button" role="tab" id={base + '-tab-' + index}
            aria-controls={base + '-panel-' + index} aria-selected={active === tab.value}
            className="am-tab" tabIndex={active === tab.value ? 0 : -1}
            ref={(node) => {
              if (node) buttons.current.set(tab.value, node)
              else buttons.current.delete(tab.value)
            }}
            onClick={() => onChange(tab.value)} onKeyDown={(event) => navigate(event, index)}
          >
            {tab.label}
          </button>
        ))}
      </div>
      {items.map((tab, index) => (
        <div
          key={tab.value} id={base + '-panel-' + index} role="tabpanel" aria-labelledby={base + '-tab-' + index}
          hidden={active !== tab.value} tabIndex={0} className={cn('am-tabpanel', active !== tab.value && 'hidden')}
        >
          {tab.content}
        </div>
      ))}
    </div>
  )
}
