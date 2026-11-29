import { useState } from 'react'
import { cn } from '../../lib/cn.ts'
import type { ProjectedTask } from '../../state/model.ts'
import { cacheHitPercent, shadowPrice } from '../../state/selectors.ts'
import { Button } from '../primitives/Button.tsx'

const count = new Intl.NumberFormat()
const percent = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })
const usd = new Intl.NumberFormat(undefined, { style: 'currency', currency: 'USD', maximumFractionDigits: 6 })
const rows = [
  { key: 'id', label: 'Task ID', copy: true },
  { key: 'branch', label: 'Branch' },
  { key: 'model', label: 'Model' },
  { key: 'harness', label: 'Harness' },
  { key: 'agent', label: 'Agent' },
  { key: 'worktree', label: 'Worktree' },
  { key: 'base_ref', label: 'Base ref' },
  { key: 'session', label: 'Session', copy: true },
  { key: 'provider_id', label: 'Provider ID', copy: true },
] as const

function CopyValue({ label, value }: { label: string; value: string }) {
  const [status, setStatus] = useState<'copied' | 'failed'>()
  async function copy() {
    try {
      await navigator.clipboard.writeText(value)
      setStatus('copied')
    } catch {
      setStatus('failed')
    }
  }
  return (
    <>
      <Button size="sm" variant="ghost" className="justify-self-end"
        aria-label={(status === 'copied' ? 'Copied ' : 'Copy ') + label} onClick={() => void copy()}>
        {status === 'copied' ? 'Copied' : 'Copy'}
      </Button>
      <span role="status" className={cn('col-span-full text-xs', status === 'failed' ? 'text-deny' : 'sr-only')}>
        {status === 'failed' ? 'Clipboard unavailable. Select the value to copy it.' : status === 'copied' ? label + ' copied.' : ''}
      </span>
    </>
  )
}

export function TaskDetails({ task }: { task: ProjectedTask }) {
  const { usage } = task
  const metrics = [
    ['Input tokens', count.format(usage.input)],
    ['Output tokens', count.format(usage.output)],
    ['Cache read', count.format(usage.cache_read)],
    ['Cache write', count.format(usage.cache_write)],
    ['Cache-hit rate', percent.format(cacheHitPercent(usage)) + '%'],
    ['Shadow price', usd.format(shadowPrice(usage))],
  ]
  return (
    <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-4 py-3">
      <section>
        <h3 className="mb-2 font-medium">Task</h3>
        <dl className="divide-y divide-line rounded-md border border-line bg-bg-0">
          {rows.map((row) => {
            const value = task[row.key]
            const canCopy = 'copy' in row && value
            return (
              <div key={row.key} className="grid grid-cols-[clamp(4.5rem,25%,6rem)_minmax(0,1fr)] gap-x-2 px-3 py-2">
                <dt className="self-center text-xs text-fg-2">{row.label}</dt>
                <dd className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-1.5">
                  {value ? <code className="wrap-anywhere">{value}</code> : <span className="text-xs text-fg-2">—</span>}
                  {canCopy && <CopyValue key={value} label={row.label} value={value} />}
                </dd>
              </div>
            )
          })}
          <div className="grid grid-cols-[clamp(4.5rem,25%,6rem)_minmax(0,1fr)] items-center gap-x-2 px-3 py-2">
            <dt className="text-xs text-fg-2">Turns</dt><dd className="font-mono">{count.format(task.turns.length)}</dd>
          </div>
        </dl>
      </section>
      <section>
        <h3 className="mb-2 font-medium">Usage</h3>
        <dl className="grid grid-cols-2 gap-px overflow-hidden rounded-md border border-line bg-line">
          {metrics.map(([label, value]) => (
            <div key={label} className="min-w-0 bg-bg-0 px-3 py-2">
              <dt className="mb-0.5 text-xs text-fg-2">{label}</dt>
              <dd className="font-mono wrap-anywhere">{value}</dd>
            </div>
          ))}
        </dl>
      </section>
    </div>
  )
}
