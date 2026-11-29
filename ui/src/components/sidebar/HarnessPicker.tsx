import { Button } from '../primitives/Button.tsx'
import { Spinner } from '../primitives/Spinner.tsx'
import { harnessKey } from './submission.ts'

import type { Catalog } from './useHarnessCatalog.ts'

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
