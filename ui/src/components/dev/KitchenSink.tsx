import { useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Button } from '../primitives/Button.tsx'
import { Chip } from '../primitives/Chip.tsx'
import { chipTones } from '../primitives/chipTones.ts'
import { Dialog } from '../primitives/Dialog.tsx'
import { Field } from '../primitives/Field.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { iconNames } from '../primitives/icons.ts'
import { Kbd } from '../primitives/Kbd.tsx'
import { Segmented } from '../primitives/Segmented.tsx'
import { Spinner } from '../primitives/Spinner.tsx'
import { Tabs } from '../primitives/Tabs.tsx'
import { Toasts } from '../primitives/Toasts.tsx'
import type { Toast } from '../primitives/Toasts.tsx'
import { Tooltip } from '../primitives/Tooltip.tsx'
import { ThemeButton } from '../shell/ThemeButton.tsx'

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="min-w-0 rounded-lg border border-line bg-bg-1 p-5">
      <h2 className="mb-4 font-semibold">{title}</h2>
      {children}
    </section>
  )
}

const chipLabels = {
  neutral: 'Idle', ok: 'Allow', deny: 'Deny', warn: 'Needs approval', info: 'Working', signal: 'Signal', pin: 'Pin injected',
}

const tabItems = [
  { value: 'diff', label: 'Diff', content: <code>calc/calc.go</code> },
  { value: 'details', label: 'Details', content: <span>Turn 2 starts from a saved checkpoint.</span> },
] as const

const segments = [
  { value: 'all', label: 'All' }, { value: 'active', label: 'Active' }, { value: 'archived', label: 'Archived', disabled: true },
] as const

export default function KitchenSink() {
  const [open, setOpen] = useState(false)
  const [tab, setTab] = useState<'diff' | 'details'>('diff')
  const [filter, setFilter] = useState<'all' | 'active' | 'archived'>('all')
  const [toasts, setToasts] = useState<Toast[]>([])
  const nextToast = useRef(0)

  function showToast(urgent: boolean) {
    const id = String(++nextToast.current)
    setToasts((current) => [...current, {
      id, message: urgent ? 'The connection dropped.' : 'Checkpoint saved.', tone: urgent ? 'deny' : 'ok', urgent,
    }])
  }

  return (
    <main className="mx-auto max-w-6xl p-5 sm:p-8">
      <header className="mb-5 flex items-center justify-between border-b border-line pb-4">
        <div className="flex items-center gap-2.5"><Icon name="workspace" size={20} /><h1 className="text-lg font-semibold">AMASE component gallery</h1></div>
        <ThemeButton />
      </header>
      <div className="grid gap-4 md:grid-cols-2">
        <Group title="Buttons">
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="primary"><Icon name="play" />Run turn</Button>
            <Button variant="secondary">View diff</Button>
            <Button variant="ghost" size="sm">Cancel</Button>
            <Button variant="danger" size="sm"><Icon name="stop" />Interrupt</Button>
            <Button disabled size="sm">Unavailable</Button>
          </div>
        </Group>
        <Group title="Status chips">
          <div className="flex flex-wrap gap-2">{chipTones.map((tone) => <Chip tone={tone} key={tone}>{chipLabels[tone]}</Chip>)}</div>
        </Group>
        <Group title="Fields">
          <div className="grid gap-3">
            <Field label="Repository" hint="Choose a registered workspace path." control={{ defaultValue: '/workspace/amase-demo' }} />
            <Field label="Harness" as="select" control={{ defaultValue: 'claude' }}>
              <option value="claude">Claude</option><option value="codex">Codex</option><option value="acp">ACP</option>
            </Field>
            <Field label="Prompt" as="textarea" control={{ rows: 2 }} error="Enter a prompt to start a turn." />
          </div>
        </Group>
        <Group title="Tabs and segmented control">
          <Tabs label="Inspector" items={tabItems} value={tab} onChange={setTab} />
          <div className="mt-4"><Segmented label="Task filter" options={segments} value={filter} onChange={setFilter} /></div>
        </Group>
        <Group title="Dialog and shortcuts">
          <div className="flex flex-wrap items-center gap-3">
            <Button onClick={() => setOpen(true)}>Open dialog</Button>
            <Tooltip label="Toggle inspector">{(id) => <Button size="sm" aria-describedby={id}><Icon name="inspector" />Inspector <Kbd>]</Kbd></Button>}</Tooltip>
            <Kbd>Esc</Kbd>
          </div>
        </Group>
        <Group title="Loading and notifications">
          <div className="flex flex-wrap items-center gap-3">
            <Spinner label="Replaying events…" />
            <Button size="sm" onClick={() => showToast(false)}>Confirm</Button>
            <Button variant="danger" size="sm" onClick={() => showToast(true)}>Show error</Button>
          </div>
        </Group>
        <Group title="Icons">
          <ul className="grid grid-cols-3 gap-2 sm:grid-cols-4">
            {iconNames.map((name) => <li className="flex min-w-0 items-center gap-1.5 text-fg-2" key={name}><Icon name={name} /><span className="break-all text-xs">{name}</span></li>)}
          </ul>
        </Group>
      </div>
      <Dialog open={open} onClose={() => setOpen(false)} title="Interrupt turn?" description="The running turn will stop and any pending approval will expire.">
        <div className="mt-5 flex justify-end gap-2">
          <Button autoFocus onClick={() => setOpen(false)}>Cancel</Button>
          <Button variant="danger" onClick={() => { setOpen(false); showToast(false) }}>Interrupt</Button>
        </div>
      </Dialog>
      <Toasts items={toasts} onDismiss={(id) => setToasts((current) => current.filter((toast) => toast.id !== id))} />
    </main>
  )
}
