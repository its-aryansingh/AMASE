import { useState } from 'react'
import { useStore } from '../../state/store.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { count } from '../shell/format.ts'

export function RecoveryBanner() {
  const recovery = useStore((state) => state.recovery)
  const started = useStore((state) => state.daemon.started_seq)
  const [dismissed, setDismissed] = useState<number>()
  if (!recovery || dismissed === started) return null

  const interrupted = recovery.interrupted_turns ?? 0
  const expired = recovery.expired_approvals ?? 0
  return (
    <aside className="recovery-banner" aria-label="Daemon recovery">
      <Icon name="rewind" size={20} />
      <div className="min-w-0">
        <h2 className="font-semibold">Recovered after an unclean shutdown</h2>
        <p className="mt-0.5">{count(interrupted)} interrupted {interrupted === 1 ? 'turn' : 'turns'} · {count(expired)} expired {expired === 1 ? 'approval' : 'approvals'}</p>
        {recovery.possible_receipt_gap && <p className="mt-0.5">The receipts ledger may have a gap.</p>}
      </div>
      <Button onClick={() => setDismissed(started)} className="pane-toggle ml-auto self-start" variant="ghost" size="sm"
        aria-label="Dismiss recovery banner" title="Dismiss recovery banner"><Icon name="x" /></Button>
    </aside>
  )
}
