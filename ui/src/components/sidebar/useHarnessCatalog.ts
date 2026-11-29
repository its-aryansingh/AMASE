import { useEffect, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { apiErrorToast } from '../../api/errors.ts'
import type { HarnessInfo } from '../../api/types.ts'
import { harnessKey } from './submission.ts'

const storageKey = 'amase.run-on'
export type Catalog = { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; options: HarnessInfo[] }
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

