import { useContext, useId, useRef, useState } from 'react'
import { ApiError } from '../../api/client.ts'
import type { Api } from '../../api/client.ts'
import type { ProjectedTask } from '../../state/model.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { InterruptButton, TurnControlsContext } from './TurnControls.tsx'

export function Composer({ api, task }: { api: Api; task: ProjectedTask }) {
  const controls = useContext(TurnControlsContext)
  const last = task.turns.at(-1)
  const closed = task.sessionEnded !== undefined || task.removed || last?.stop_reason === 'daemon_crash'
  const [prompt, setPrompt] = useState('')
  const [acceptedTurn, setAcceptedTurn] = useState<number>()
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string>()
  const submitting = useRef(false)
  const id = useId()
  const waiting = acceptedTurn !== undefined && acceptedTurn > (last?.n ?? 0)
  const disabled = closed || !!controls?.running || sending || waiting
  const placeholder = closed ? 'This task session is closed.' : controls?.running ? 'A turn is in progress…' : 'Send a follow-up prompt…'

  async function send() {
    if (!prompt.trim() || disabled || submitting.current) return
    submitting.current = true
    setSending(true)
    setError(undefined)
    try {
      const response = await api.sendTurn(task.id, { prompt: prompt.trim() })
      setAcceptedTurn(response.turn)
      setPrompt('')
    } catch (error: unknown) {
      setError(error instanceof ApiError ? error.message : 'Could not send the turn. Try again.')
    } finally {
      submitting.current = false
      setSending(false)
    }
  }

  return (
    <footer className="timeline-footer">
      <form className="timeline-composer" onSubmit={(event) => { event.preventDefault(); void send() }}>
        <label htmlFor={id} className="sr-only">Follow-up prompt</label>
        <textarea id={id} rows={2} value={prompt} onChange={(event) => setPrompt(event.target.value)}
          className="am-field-control composer-input" placeholder={placeholder} disabled={disabled}
          onKeyDown={(event) => {
            if (event.key === 'Enter' && (event.ctrlKey || event.metaKey) && !event.nativeEvent.isComposing && !event.repeat) {
              event.preventDefault()
              event.currentTarget.form?.requestSubmit()
            }
          }} />
        <div className="composer-actions">
          <InterruptButton />
          <Button type="submit" variant="primary" disabled={disabled || !prompt.trim()} aria-keyshortcuts="Control+Enter Meta+Enter">
            <Icon name="play" />{sending ? 'Sending…' : waiting ? 'Queued…' : 'Send turn'}<Kbd>Ctrl/⌘ Enter</Kbd>
          </Button>
        </div>
        {error !== undefined && <p role="status" className="workspace-error composer-error">{error}</p>}
        {controls?.interruptError !== undefined && <p role="status" className="workspace-error composer-error">{controls.interruptError}</p>}
      </form>
    </footer>
  )
}
