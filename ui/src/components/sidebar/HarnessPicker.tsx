import { useEffect, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { apiErrorToast } from '../../api/errors.ts'
import type { HarnessInfo } from '../../api/types.ts'
import { Button } from '../primitives/Button.tsx'
import { Spinner } from '../primitives/Spinner.tsx'
import { harnessKey } from './submission.ts'

const storageKey = 'amase.run-on'
type Catalog = { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; options: HarnessInfo[] }
const noOptions: HarnessInfo[] = []

export function useHarnessCatalog(api: Api, multi: boolean) {
  const [catalog, setCatalog] = useState<Catalog>({ kind: 'loading' })
  const [remembered, setRemembered] = useState<string[]>(() => {
    try {
      const stored: unknown = JSON.parse(localStorage.getItem(storageKey) ?? '[]')
      return Array.isArray(stored) ? stored.filter((key): key is string => typeof key === 'string') : []
    } catch { return [] }
  })
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    let current = true
    void api.harnesses().then(
      (options) => { if (current) setCatalog({ kind: 'ready', options }) },
      (error: unknown) => {
        if (current) setCatalog({ kind: 'error', message: apiErrorToast(error, 'harnesses', 'Could not load agents.') })
      },
    )
    return () => { current = false }
  }, [api, attempt])

  const options = catalog.kind === 'ready' ? catalog.options : noOptions
  const available = options.filter((option) => option.available).map(({ id, agent }) => harnessKey(id, agent))
  const limit = multi ? 4 : 1
  const selected = available.filter((key) => remembered.includes(key)).slice(0, limit)
  if (selected.length === 0 && available[0]) selected.push(available[0])

  function toggle(key: string) {
    const checked = selected.includes(key)
    if (checked && selected.length === 1) return
    if (!checked && multi && selected.length === limit) return
    const next = checked ? selected.filter((value) => value !== key) : multi ? [...selected, key] : [key]
    setRemembered(next)
    try { localStorage.setItem(storageKey, JSON.stringify(next)) } catch { /* Storage can be disabled. */ }
  }

  function retry() {
    setCatalog({ kind: 'loading' })
    setAttempt((value) => value + 1)
  }
  return { catalog, options, selected, toggle, retry }
}

export function HarnessPicker({ catalog, selected, toggle, retry, multi }: {
  catalog: Catalog
  selected: string[]
  toggle: (key: string) => void
  retry: () => void
  multi: boolean
}) {
  return (
    <fieldset className="agent-picker">
      <legend className="font-medium">Run on</legend>
      {catalog.kind === 'loading' && <p role="status" className="flex items-center gap-2 text-fg-2"><Spinner /> Loading agents…</p>}
      {catalog.kind === 'error' && <div className="flex flex-wrap items-center gap-2"><p role="alert" className="workspace-error">{catalog.message}</p><Button onClick={retry}>Retry</Button></div>}
      {catalog.kind === 'ready' && <>
        {!catalog.options.some((option) => option.available) && <p className="text-fg-2">No agents are available.</p>}
        <div className="agent-picker-grid">
          {catalog.options.map(({ id, agent, available, label, reason, version }) => {
            const key = harnessKey(id, agent)
            const checked = selected.includes(key)
            return (
              <label className="agent-option" key={key}>
                <input type={multi ? 'checkbox' : 'radio'} name="run-on" checked={checked}
                  disabled={!available} aria-disabled={available && multi && (checked ? selected.length === 1 : selected.length === 4) || undefined}
                  onChange={() => toggle(key)} />
                <span className="grid min-w-0 gap-0.5"><strong>{label}</strong>
                  {(version || reason) && <span className="text-xs text-fg-2">{available ? version : reason}</span>}
                </span>
              </label>
            )
          })}
        </div>
      </>}
    </fieldset>
  )
}
