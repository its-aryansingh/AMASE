interface Binding {
  handler: (event: KeyboardEvent) => void
  when?: () => boolean
}

const bindings = new Map<string, Set<Binding>>()

function dispatch(event: KeyboardEvent) {
  if (event.defaultPrevented || event.repeat || event.isComposing || event.altKey || event.ctrlKey || event.metaKey) return
  const target = event.target
  if (target instanceof HTMLElement &&
    (target.isContentEditable || target.closest('input, textarea, select, [role="textbox"], dialog'))) return
  if (document.querySelector('dialog:modal, :popover-open')) return

  const entries = bindings.get(event.key)
  if (!entries) return
  const binding = [...entries].findLast((entry) => entry.when?.() ?? true)
  if (!binding) return
  event.preventDefault()
  binding.handler(event)
}

export function registerKey(key: string, handler: Binding['handler'], { when }: Pick<Binding, 'when'> = {}) {
  if (bindings.size === 0) window.addEventListener('keydown', dispatch)
  const entries = bindings.get(key) ?? new Set<Binding>()
  const binding = { handler, when }
  entries.add(binding)
  bindings.set(key, entries)

  return () => {
    if (!entries.delete(binding)) return
    if (entries.size === 0) bindings.delete(key)
    if (bindings.size === 0) window.removeEventListener('keydown', dispatch)
  }
}
