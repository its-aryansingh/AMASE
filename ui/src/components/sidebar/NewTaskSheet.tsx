import { useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { ApiError } from '../../api/client.ts'
import type { Api } from '../../api/client.ts'
import { apiErrorToast } from '../../api/errors.ts'
import type { CompareResult, Issue } from '../../api/types.ts'
import { eligibleRepos } from '../../state/selectors.ts'
import { useStore } from '../../state/store.ts'
import { Button } from '../primitives/Button.tsx'
import { Dialog } from '../primitives/Dialog.tsx'
import { Field } from '../primitives/Field.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { Spinner } from '../primitives/Spinner.tsx'
import { DisabledTooltip } from '../primitives/Tooltip.tsx'
import { useCommandsDisabledReason } from '../shell/commandState.ts'
import { HarnessPicker } from './HarnessPicker.tsx'
import { useHarnessCatalog } from './useHarnessCatalog.ts'
import { IssueField } from './IssueField.tsx'
import { buildSubmission, harnessKey, selectedHarnesses } from './submission.ts'

interface SheetProps {
  api: Api
  open: boolean
  compareEnabled: boolean
  close: () => void
  created: (id: string) => void
  compared?: (result: CompareResult) => void
}

function TaskForm({ api, close, created, compared, compareEnabled, sending, setSending }: Omit<SheetProps, 'open'> & {
  sending: boolean
  setSending: (sending: boolean) => void
}) {
  const repos = useStore(eligibleRepos)
  const picker = useHarnessCatalog(api, compareEnabled)
  const [repo, setRepo] = useState('')
  const [prompt, setPrompt] = useState('')
  const [issue, setIssue] = useState<Issue>()
  const [issuePending, setIssuePending] = useState(false)
  const [models, setModels] = useState<Record<string, string>>({})
  const [budget, setBudget] = useState('')
  const [error, setError] = useState<string>()
  const [outcome, setOutcome] = useState<CompareResult>()
  const inFlight = useRef(false)
  const form = useRef<HTMLFormElement>(null)
  const notReadyReason = useCommandsDisabledReason()
  const currentRepo = repos.has(repo) ? repo : repos.keys().next().value
  const selected = selectedHarnesses(picker.options, picker.selected)
  const submission = buildSubmission({ repo: currentRepo, prompt, issue, models, budget, selected: picker.selected }, picker.options)
  const canSubmit = submission && !issuePending && !outcome && !notReadyReason

  async function submit() {
    if (!canSubmit || inFlight.current) return
    inFlight.current = true
    setSending(true)
    setError(undefined)
    try {
      if (submission.kind === 'single') {
        created((await api.createTask(submission.body)).task_id)
      } else {
        const result = await api.compare(submission.body)
        if (compared && result.tasks.every((task) => task.task_id)) compared(result)
        else setOutcome(result)
      }
    } catch (error: unknown) {
      if (error instanceof ApiError && error.comparison) setOutcome(error.comparison)
      else setError(apiErrorToast(error, submission.kind === 'single' ? 'createTask' : 'compare', 'Could not start the task. Try again.'))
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

  if (outcome) {
    const hasTasks = outcome.tasks.some((task) => task.task_id)
    return <div className="mt-5 grid gap-4">
      <h3 className="font-medium" role="status">{hasTasks ? 'Agent results' : 'No agents started'}</h3>
      <ul className="grid gap-2">
        {outcome.tasks.map(({ harness, agent, task_id, error }) => {
          const key = harnessKey(harness, agent)
          const label = picker.options.find((option) => harnessKey(option.id, option.agent) === key)?.label ?? agent ?? harness
          const message = error && apiErrorToast(new ApiError(400, error.code, error.message), 'compare')
          return <li key={key} className="agent-result">
            <span aria-hidden="true" className={task_id ? 'text-allow' : 'text-deny'}>{task_id ? '✓' : '✗'}</span>
            <div><strong>{label}</strong><p className="text-xs text-fg-2">{task_id ? 'Task started' : message || 'Could not start'}</p></div>
          </li>
        })}
      </ul>
      <div className="flex flex-wrap justify-end gap-2 border-t border-line pt-4">
        <Button onClick={close}>Close</Button>
        {!hasTasks && <Button onClick={() => setOutcome(undefined)}>Edit task</Button>}
        {hasTasks && compared && <Button variant="primary" onClick={() => compared(outcome)}>Open comparison</Button>}
      </div>
    </div>
  }

  return (
    <form ref={form} className="mt-5 grid gap-4" onKeyDown={shortcut} onSubmit={(event) => { event.preventDefault(); void submit() }}>
      <fieldset className="grid min-w-0 gap-4" disabled={sending}>
        <Field as="select" label="Repository" control={{ value: currentRepo ?? '', onChange: (event) => setRepo(event.target.value), disabled: !repos.size }}>
          {repos.size === 0 && <option value="">No repositories registered</option>}
          {[...repos].map(([id, path]) => <option key={id} value={id}>{path}</option>)}
        </Field>
        {compareEnabled && <IssueField api={api} issue={issue} prompt={prompt} onIssue={setIssue} onPrompt={setPrompt} onPending={setIssuePending} />}
        <Field as="textarea" label="Prompt" control={{
          value: prompt, onChange: (event) => setPrompt(event.target.value), rows: 4, required: true, autoFocus: true,
          placeholder: 'What should the agent work on?', className: 'resize-y',
        }} />
        <HarnessPicker {...picker} multi={compareEnabled} />
        <details className="task-advanced">
          <summary>Advanced</summary>
          <div className="mt-3 grid gap-3 sm:grid-cols-2">
            {selected.map(({ id, agent, label }) => {
              const key = harnessKey(id, agent)
              return <Field key={key} label={label + ' model (optional)'} control={{
                value: models[key] ?? '', onChange: (event) => setModels({ ...models, [key]: event.target.value }), placeholder: 'Agent default',
              }} />
            })}
            <Field label="Budget in USD (optional)" control={{
              type: 'number', step: 'any', min: 0, value: budget, onChange: (event) => setBudget(event.target.value), placeholder: 'No limit',
            }} />
          </div>
        </details>
      </fieldset>
      {!repos.size && <p className="text-fg-2">Start the daemon with <code>amase serve --repo &lt;dir&gt;</code> to register a repository.</p>}
      {error !== undefined && <p role="alert" className="workspace-error">{error}</p>}
      <div className="flex flex-wrap items-center justify-end gap-2 border-t border-line pt-4">
        <Button onClick={close} disabled={sending}>Cancel</Button>
        <DisabledTooltip reason={notReadyReason} align="end">
          {(describedby) => (
            <Button type="submit" variant="primary" disabled={!canSubmit || sending}
              aria-keyshortcuts="Control+Enter Meta+Enter" aria-describedby={describedby} title={notReadyReason}>
              {sending ? <><Spinner /> Starting…</> : selected.length > 1 ? `Run on ${selected.length} agents` : 'Start task'}
              <Kbd>Ctrl/⌘ Enter</Kbd>
            </Button>
          )}
        </DisabledTooltip>
      </div>
    </form>
  )
}

export function NewTaskSheet({ open, close, ...props }: SheetProps) {
  const [sending, setSending] = useState(false)
  const dismiss = () => { if (!sending) close() }
  return (
    <Dialog open={open} onClose={dismiss} title="New task" className="task-sheet">
      {open && <TaskForm {...props} close={dismiss} sending={sending} setSending={setSending} />}
    </Dialog>
  )
}
