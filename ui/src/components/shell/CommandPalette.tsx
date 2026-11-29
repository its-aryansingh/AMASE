import { useEffect, useState } from 'react'
import { Button } from '../primitives/Button.tsx'
import { Dialog } from '../primitives/Dialog.tsx'
import { Field } from '../primitives/Field.tsx'
import { Icon } from '../primitives/Icon.tsx'

export function CommandPalette({ newTask, compare }: { newTask?: () => void; compare?: () => void }) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  function show() { setQuery(''); setOpen(true) }

  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      if (event.key.toLowerCase() !== 'k' || (!event.metaKey && !event.ctrlKey) || event.repeat || event.isComposing ||
          event.defaultPrevented || document.querySelector('dialog:modal')) return
      event.preventDefault()
      setQuery('')
      setOpen(true)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  const actions = [
    { label: 'New task', run: newTask },
    { label: 'Compare agents for this issue', run: compare },
  ].flatMap(({ label, run }) => run && label.toLowerCase().includes(query.trim().toLowerCase()) ? [{ label, run }] : [])

  function run(action: () => void) {
    setOpen(false)
    requestAnimationFrame(action)
  }

  return <>
    <Button size="sm" variant="ghost" className="pane-toggle" onClick={show}
      aria-label="Command palette" aria-keyshortcuts="Control+K Meta+K" title="Command palette (Ctrl/⌘ K)"><Icon name="search" /></Button>
    <Dialog open={open} onClose={() => setOpen(false)} title="Command palette">
      {open && <div className="mt-4 grid gap-3">
        <Field label="Find a command" control={{ value: query, autoFocus: true, onChange: (event) => setQuery(event.target.value),
          onKeyDown: (event) => {
            const first = actions[0]
            if (event.key === 'Enter' && first && !event.nativeEvent.isComposing) { event.preventDefault(); run(first.run) }
          },
        }} />
        {actions.length ? <ul className="grid gap-1">{actions.map((action) => (
          <li key={action.label}><Button className="w-full justify-start" variant="ghost" onClick={() => run(action.run)}>{action.label}</Button></li>
        ))}</ul> : <p className="text-fg-2">No commands available.</p>}
      </div>}
    </Dialog>
  </>
}
