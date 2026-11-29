import type { Api } from '../../api/client.ts'
import { cn } from '../../lib/cn.ts'
import type { ProjectedApproval } from '../../state/model.ts'
import { cacheHitPercent, pendingApprovals, shadowPrice } from '../../state/selectors.ts'
import { useStore } from '../../state/store.ts'
import { Button } from '../primitives/Button.tsx'
import { Chip } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { count, decimal, usd } from './format.ts'
import { ShortcutHelp } from './ShortcutHelp.tsx'
import { ThemeButton } from './ThemeButton.tsx'
import { useAudit } from './useAudit.ts'

interface TopStripProps {
  api: Api
  demo: boolean
  retryVersion: number
  sidebar: boolean
  inspector: boolean
  toggleSidebar: () => void
  toggleInspector: () => void
  focusApproval: (approval: ProjectedApproval) => void
}

function Ledger({ api, retryVersion }: Pick<TopStripProps, 'api' | 'retryVersion'>) {
  const audit = useAudit(api, retryVersion)
  const result = audit && 'result' in audit ? audit.result : undefined
  if (!audit) return <span role="status" className="text-fg-2">Verifying ledger…</span>
  if (result?.ok) return (
    <Chip tone="ok" title={count(result.records) + ' verified records'}>
      <Icon name="shield" /> Ledger OK {result.tip && <code>{result.tip.slice(0, 8)}</code>}
    </Chip>
  )

  const error = 'error' in audit ? audit.error : result?.error
  return (
    <details className="ledger-error" open>
      <summary className="list-none"><Chip tone="deny"><Icon name="alert" />{result ? 'Chain broken' : 'Ledger unavailable'}</Chip></summary>
      {error && <p className="ledger-error-message">{error}</p>}
    </details>
  )
}

export function TopStrip({ api, demo, retryVersion, sidebar, inspector, toggleSidebar, toggleInspector, focusApproval }: TopStripProps) {
  const connection = useStore((state) => state.connection.status)
  const usage = useStore((state) => state.usage)
  const approvals = useStore((state) => state.approvals)
  const signals = useStore((state) => state.signalCount)
  const pending = pendingApprovals({ approvals })
  const first = pending[0]
  const approvalLabel = pending.length === 1 ? 'approval' : 'approvals'
  const stream = demo ? 'DEMO DATA' : {
    connecting: 'Connecting', replaying: 'Replaying', retrying: 'Reconnecting', online: 'Live', failed: 'Disconnected',
  }[connection]

  return (
    <header className="workspace-top">
      <div className="flex min-w-0 items-center gap-2.5">
        <Button variant="ghost" size="sm" className="pane-toggle" onClick={toggleSidebar}
          aria-label={sidebar ? 'Collapse tasks' : 'Expand tasks'} aria-expanded={sidebar} aria-controls="workspace-sidebar"
          aria-keyshortcuts="[" title="Toggle tasks ([)">
          <Icon name="sidebar" size={20} />
        </Button>
        <span className="flex items-center gap-1.5 whitespace-nowrap font-semibold"><Icon name="workspace" />AMASE</span>
        <Chip className="workspace-stream" tone={demo ? 'neutral' : connection === 'online' ? 'ok' : connection === 'failed' ? 'deny' : 'warn'}>
          <span aria-hidden="true" className={cn('size-1.5 rounded-full bg-current')} />{stream}
        </Chip>
      </div>
      <dl className="shell-metrics items-center gap-5 text-xs">
        <div className="shell-metric"><dt>Tokens in/out</dt><dd className="font-mono">{count(usage.input)} / {count(usage.output)}</dd></div>
        <div className="shell-metric"><dt>Cache hit</dt><dd className="font-mono">{decimal(cacheHitPercent(usage))}%</dd></div>
        <div className="shell-metric"><dt>Shadow price</dt><dd className="font-mono">{usd(shadowPrice(usage))}</dd></div>
        <div className="shell-metric text-signal"><dt className="sr-only">Signals</dt><dd className="flex items-center gap-1.5"><Icon name="signal" />{count(signals)} {signals === 1 ? 'signal' : 'signals'}</dd></div>
      </dl>
      <div className="flex shrink-0 items-center gap-1.5">
        <div className="shell-ledger mr-1" aria-live="polite"><Ledger api={api} retryVersion={retryVersion} /></div>
        <Button size="sm" className={cn('approval-counter', Boolean(first) && 'text-warn')} disabled={!first}
          aria-label={count(pending.length) + ' pending ' + approvalLabel} title={first ? 'Focus earliest pending approval' : 'No pending approvals'}
          onClick={() => { if (first) focusApproval(first) }}>
          <Icon name="clock" />{count(pending.length)}<span className="approval-counter-label">{approvalLabel}</span>
        </Button>
        <ThemeButton />
        <ShortcutHelp />
        <Button variant="ghost" size="sm" className="pane-toggle" onClick={toggleInspector}
          aria-label={inspector ? 'Close inspector' : 'Open inspector'} aria-expanded={inspector} aria-controls="workspace-inspector"
          aria-keyshortcuts="]" title="Toggle inspector (])">
          <Icon name="inspector" size={20} />
        </Button>
      </div>
    </header>
  )
}
