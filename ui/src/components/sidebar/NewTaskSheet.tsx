import { useId, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import type { Api } from '../../api/client.ts'
import { apiErrorToast } from '../../api/errors.ts'
import { eligibleRepos } from '../../state/selectors.ts'
import type { Harness } from '../../api/types.ts'
import { useStore } from '../../state/store.ts'
import { Button } from '../primitives/Button.tsx'
import { Dialog } from '../primitives/Dialog.tsx'
import { Field } from '../primitives/Field.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { Segmented } from '../primitives/Segmented.tsx'
import { DisabledTooltip } from '../primitives/Tooltip.tsx'
import { useCommandsDisabledReason } from '../shell/commandState.ts'

const harnesses = [
  { value: 'claude', label: 'Claude' }, { value: 'codex', label: 'Codex' }, { value: 'acp', label: 'ACP' },
] as const

interface SheetProps {
  api: Api
  open: boolean
  close: () => void
  created: (id: string) => void
}

function TaskForm({ api, close, created, sending, setSending }: Omit<SheetProps, 'open'> & {
  sending: boolean
  setSending: (sending: boolean) => void
}) {
  const repos = useStore(eligibleRepos)
  const [repo, setRepo] = useState('')
  const [harness, setHarness] = useState<Harness>('claude')
  const [prompt, setPrompt] = useState('')
  const [model, setModel] = useState('')
  const [maxUsd, setMaxUsd] = useState('')
  const [error, setError] = useState<string>()
  const inFlight = useRef(false)
  const form = useRef<HTMLFormElement>(null)
  const uid = useId()
  const currentRepo = repos.has(repo) ? repo : repos.keys().next().value
  const budget = maxUsd === '' ? undefined : Number(maxUsd)
  const ready = Boolean(currentRepo && prompt.trim() && (budget === undefined || (Number.isFinite(budget) && budget >= 0)))
  const notReadyReason = useCommandsDisabledReason()

  async function submit() {
    if (!currentRepo || !ready || inFlight.current || notReadyReason) return
    inFlight.current = true
    setSending(true)
    setError(undefined)
    try {
      const response = await api.createTask({
        repo: currentRepo, harness, prompt: prompt.trim(), model: model.trim() || undefined, max_usd: budget,
      })
      created(response.task_id)
    } catch (error: unknown) {
      setError(apiErrorToast(error, 'createTask', 'Could not create the task. Try again.'))
    } finally {
      inFlight.current = false
      setSending(false)
    }
  }

  function shortcut(event: KeyboardEvent<HTMLFormElement>) {
    if (event.key === 'Enter' && (event.metaKey || event.ctrlKey) && !event.nativeEvent.isComposing && !event.repeat) {
      event.preventDefault()
      form.current?.requestSubmit()
    }
  }

  return (
    <form ref={form} className="mt-5 grid gap-4" onKeyDown={shortcut} onSubmit={(event) => { event.preventDefault(); void submit() }}>
      <fieldset className="grid gap-4" disabled={sending}>
        <Field as="select" label="Repository" control={{ value: currentRepo ?? '', onChange: (event) => setRepo(event.target.value), disabled: !repos.size }}>
          {repos.size === 0 && <option value="">No repositories registered</option>}
          {[...repos].map(([id, path]) => <option key={id} value={id}>{path}</option>)}
        </Field>
        <div className="grid gap-1.5">
          <span className="font-medium">Harness</span>
          <Segmented label="Harness" value={harness} options={harnesses} onChange={setHarness} />
        </div>
        <Field id={uid + '-prompt'} as="textarea" label="Prompt" control={{
          value: prompt, onChange: (event) => setPrompt(event.target.value), rows: 4, required: true, autoFocus: true,
          placeholder: 'What should the agent work on?', className: 'resize-y',
        }} />
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Model (optional)" control={{ value: model, onChange: (event) => setModel(event.target.value), placeholder: 'Harness default' }} />
          <Field label="Budget in USD (optional)" control={{
            type: 'number', step: 'any', min: 0, value: maxUsd, onChange: (event) => setMaxUsd(event.target.value), placeholder: 'No limit',
          }} />
        </div>
      </fieldset>
      {!repos.size && <p className="text-fg-2">Start the daemon with <code>amase serve --repo &lt;dir&gt;</code> to register a repository.</p>}
      {error !== undefined && <p role="status" className="workspace-error">{error}</p>}
      <div className="flex flex-wrap items-center justify-end gap-2 border-t border-line pt-4">
        <Button onClick={close} disabled={sending}>Cancel</Button>
        <DisabledTooltip reason={notReadyReason} align="end">
          {(describedby) => (
            <Button type="submit" variant="primary" disabled={!ready || sending || Boolean(notReadyReason)}
              aria-keyshortcuts="Control+Enter Meta+Enter" aria-describedby={describedby} title={notReadyReason}>
              {sending ? 'Creating task…' : 'Create task'}<Kbd>Ctrl/⌘ Enter</Kbd>
            </Button>
          )}
        </DisabledTooltip>
      </div>
    </form>
  )
}

export function NewTaskSheet({ open, close, api, created }: SheetProps) {
  const [sending, setSending] = useState(false)
  const dismiss = () => { if (!sending) close() }
  return (
    <Dialog open={open} onClose={dismiss} title="New task" description="Start an agent in an isolated worktree.">
      {open && <TaskForm api={api} close={dismiss} created={created} sending={sending} setSending={setSending} />}
    </Dialog>
  )
}
