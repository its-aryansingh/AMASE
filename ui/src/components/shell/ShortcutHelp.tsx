import { useEffect, useId, useRef } from 'react'
import { registerKey } from '../../lib/keys.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'

const shortcuts = [
  ['n', 'New task'],
  ['j', 'Next task'],
  ['k', 'Previous task'],
  ['a', 'Approve the focused request'],
  ['d', 'Focus the denial reason'],
  ['i', 'Interrupt the running turn'],
  ['r', 'Rewind the selected inspector turn'],
  ['[', 'Toggle the task list'],
  [']', 'Toggle the inspector'],
  ['t', 'Toggle the theme'],
  ['Esc', 'Close a dialog or drawer'],
  ['?', 'Open keyboard shortcuts'],
] as const

export function ShortcutHelp() {
  const id = useId()
  const trigger = useRef<HTMLButtonElement>(null)
  const panel = useRef<HTMLDivElement>(null)
  const close = useRef<HTMLButtonElement>(null)

  useEffect(() => registerKey('?', () => {
    trigger.current?.click()
    if (panel.current?.matches(':popover-open')) close.current?.focus()
  }), [])

  return (
    <>
      <Button ref={trigger} variant="ghost" size="sm" className="pane-toggle" popoverTarget={id}
        aria-label="Keyboard shortcuts" aria-keyshortcuts="?" title="Keyboard shortcuts (?)">
        <Icon name="keyboard" size={20} />
      </Button>
      <div id={id} ref={panel} popover="auto" role="dialog" aria-labelledby={id + '-title'} className="shortcut-help">
        <div className="flex items-center justify-between gap-3">
          <h2 id={id + '-title'} className="font-semibold">Keyboard shortcuts</h2>
          <Button ref={close} variant="ghost" size="sm" className="pane-toggle" popoverTarget={id}
            popoverTargetAction="hide" aria-label="Close keyboard shortcuts">
            <Icon name="x" />
          </Button>
        </div>
        <dl className="mt-2 grid gap-1">
          {shortcuts.map(([key, action]) => (
            <div key={key} className="grid grid-cols-[2.75rem_1fr] items-center gap-2">
              <dt><Kbd>{key}</Kbd></dt><dd className="text-fg-2">{action}</dd>
            </div>
          ))}
        </dl>
      </div>
    </>
  )
}
