import { useRef, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { apiErrorToast } from '../../api/errors.ts'
import type { ProjectedApproval } from '../../state/model.ts'
import { useNow } from '../../state/now.tsx'
import { useStore } from '../../state/store.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { DisabledTooltip } from '../primitives/Tooltip.tsx'
import { useCommandsDisabledReason } from '../shell/commandState.ts'
import { approvalOutcome } from './approvalStatus.ts'
import { InterruptButton } from './TurnControls.tsx'

function Countdown({ deadline, requestedAt }: Pick<ProjectedApproval, 'deadline' | 'requestedAt'>) {
  const now = useNow(250)
  const end = Date.parse(deadline)
  const remaining = Math.max(0, end - now)
  const began = requestedAt ? Date.parse(requestedAt) : end - 120_000
  const progress = Math.min(100, remaining / Math.max(1, end - began) * 100)
  const seconds = Math.ceil(remaining / 1000)
  const time = Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0')
  if (!Number.isFinite(remaining)) return <span>Deadline unavailable</span>
  return (
    <span role="timer" aria-live="off" className="approval-countdown"
      aria-label={seconds ? time + ' remaining' : 'Deadline reached'} title={new Date(end).toLocaleString()}>
      <svg width="17" height="17" viewBox="0 0 20 20" fill="none" aria-hidden="true">
        <circle cx="10" cy="10" r="8" stroke="currentColor" strokeWidth="1.75" className="opacity-25" />
        <circle cx="10" cy="10" r="8" pathLength="100" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round"
          strokeDasharray={progress + ' 100'} transform="rotate(-90 10 10)" className="approval-ring" />
      </svg>
      <code>{seconds ? time : 'Time elapsed'}</code>
    </span>
  )
}

function PendingApproval({ api, approval }: { api: Api; approval: ProjectedApproval }) {
  const [reason, setReason] = useState('')
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string>()
  const inFlight = useRef(false)
  const notReadyReason = useCommandsDisabledReason()

  async function decide(decision: 'allow' | 'deny') {
    if (inFlight.current || notReadyReason) return
    inFlight.current = true
    setSending(true)
    setError(undefined)
    try {
      await api.decide(approval.id, { decision, reason: decision === 'deny' ? reason.trim() || undefined : undefined })
    } catch (error: unknown) {
      inFlight.current = false
      setSending(false)
      setError(apiErrorToast(error, 'decide', 'Could not submit the approval decision. Try again.'))
    }
  }

  return (
    <section data-approval-id={approval.id} tabIndex={-1} aria-label={'Pending approval for ' + approval.tool} className="approval-card">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="flex items-center gap-2 font-semibold text-warn"><Icon name="clock" />Approval required</span>
        <Countdown deadline={approval.deadline} requestedAt={approval.requestedAt} />
      </div>
      {approval.reason && <p className="mt-1.5 whitespace-pre-wrap wrap-anywhere text-fg-2">{approval.reason}</p>}
      {approval.rules && approval.rules.length > 0 && <p className="mt-1 font-mono wrap-anywhere text-warn">{approval.rules.join(' · ')}</p>}
      <form className="mt-3 grid gap-2.5" onSubmit={(event) => { event.preventDefault(); void decide('deny') }}>
        <input data-denial-reason aria-label="Reason for denial (optional)" placeholder="Reason for denial (optional)"
          value={reason} onChange={(event) => setReason(event.target.value)} disabled={sending || Boolean(notReadyReason)}
          title={notReadyReason} className="am-field-control"
          onKeyDown={(event) => {
            if (event.key === 'Enter' && !event.nativeEvent.isComposing && !event.repeat) {
              event.preventDefault()
              event.currentTarget.form?.requestSubmit()
            }
          }} />
        <div className="flex flex-wrap gap-2">
          <DisabledTooltip reason={notReadyReason} align="start">
            {(describedby) => (
              <Button size="sm" variant="primary" data-approve onClick={() => void decide('allow')}
                disabled={sending || Boolean(notReadyReason)} aria-keyshortcuts="a" aria-describedby={describedby} title={notReadyReason}>
                <Icon name="check" />Approve <Kbd>a</Kbd>
              </Button>
            )}
          </DisabledTooltip>
          <DisabledTooltip reason={notReadyReason}>
            {(describedby) => (
              <Button size="sm" variant="danger" type="submit" disabled={sending || Boolean(notReadyReason)}
                aria-keyshortcuts="d" aria-describedby={describedby} title={notReadyReason}>
                <Icon name="x" />Deny <Kbd>d</Kbd>
              </Button>
            )}
          </DisabledTooltip>
          <InterruptButton size="sm" />
        </div>
        {sending && <p role="status" className="text-fg-2">Waiting for the journal to record the decision…</p>}
        {error !== undefined && <p role="alert" className="workspace-error">{error}</p>}
      </form>
    </section>
  )
}

export function ApprovalCard({ id, api }: { id: string; api: Api }) {
  const approval = useStore((state) => state.approvals.get(id))
  if (!approval) return null
  if (approval.state === 'pending') return <PendingApproval api={api} approval={approval} />
  const outcome = approvalOutcome(approval)
  const automatic = approval.state === 'expired' || approval.state === 'timed_out'
  return (
    <div className="approval-resolution" data-verdict={outcome.verdict}>
      <Icon name={outcome.verdict === 'allow' ? 'check' : 'x'} />
      <span><span className="font-medium">{outcome.label}</span>
        {automatic && ' · ' + outcome.actor}
        {approval.resolutionReason && approval.state !== 'expired' &&
          ' · ' + approval.resolutionReason}</span>
    </div>
  )
}
