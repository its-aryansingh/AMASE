import type { Api } from '../../api/client.ts'
import { cn } from '../../lib/cn.ts'
import type { ProjectedApproval } from '../../state/model.ts'
import { cacheHitPercent, pendingApprovals, shadowPrice, totalInputTokens } from '../../state/selectors.ts'
import { useStore } from '../../state/store.ts'
import { Button } from '../primitives/Button.tsx'
import { Chip } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Tooltip } from '../primitives/Tooltip.tsx'
import { count, decimal, usd } from './format.ts'
import { CommandPalette } from './CommandPalette.tsx'
import { ShortcutHelp } from './ShortcutHelp.tsx'
import { ThemeButton } from './ThemeButton.tsx'
import { useAudit } from './useAudit.ts'

interface TopStripProps {
  api: Api
  demo: boolean
  retryVersion: number
  helloVersion: number
  sidebar: boolean
  inspector: boolean
  toggleSidebar: () => void
  toggleInspector: () => void
  focusApproval: (approval: ProjectedApproval) => void
  newTask?: () => void
  compare?: () => void
}

function Ledger({ api, retryVersion, helloVersion }: Pick<TopStripProps, 'api' | 'retryVersion' | 'helloVersion'>) {
  const receiptGap = useStore((state) => state.receiptGap)
  const audit = useAudit(api, retryVersion, helloVersion)

  if (audit.status === 'loading') return <span role="status" className="text-fg-2">Verifying ledger…</span>
  if (audit.status === 'unavailable') {
    return (
      <span className="inline-flex items-center gap-1">
        <Chip tone="neutral" title={audit.error}>
          <Icon name="alert" /> Ledger unavailable
        </Chip>
        {audit.retryable && (
          <Button size="sm" variant="ghost" onClick={audit.retry} aria-label="Retry ledger verification">
            Retry
          </Button>
        )}
      </span>
    )
  }

  const { result } = audit
  const tip = /^0*$/.test(result.tip) ? undefined : result.tip.slice(0, 8)
  if (!result.ok) {
    return (
      <details className="ledger-error" open>
        <summary className="list-none"><Chip tone="deny"><Icon name="alert" />Chain broken</Chip></summary>
        {result.error && <p className="ledger-error-message">{result.error}</p>}
      </details>
    )
  }

  if (receiptGap) {
    return (
      <Tooltip label="An unclean shutdown may have lost receipts." side="bottom" align="end">
        {(id) => (
          <Chip tone="warn" aria-describedby={id}>
            <Icon name="alert" /> Ledger OK · gap possible {tip && <code>{tip}</code>}
          </Chip>
        )}
      </Tooltip>
    )
  }

  if (result.records === 0) {
    return (
      <Chip tone="neutral" title="No receipts recorded yet">
        <Icon name="shield" /> Ledger empty
      </Chip>
    )
  }

  return (
    <Chip tone="ok" title={count(result.records) + ' verified records'}>
      <Icon name="shield" /> Ledger OK {tip && <code>{tip}</code>}
    </Chip>
  )
}

export function TopStrip({
  api, demo, retryVersion, helloVersion, sidebar, inspector, toggleSidebar, toggleInspector, focusApproval, newTask, compare,
}: TopStripProps) {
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
      <div className="top-start flex min-w-0 items-center">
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
        <div className="shell-metric"><dt>Tokens in/out</dt><dd className="font-mono">{count(totalInputTokens(usage))} / {count(usage.output)}</dd></div>
        <div className="shell-metric"><dt>Cache hit</dt><dd className="font-mono">{decimal(cacheHitPercent(usage))}%</dd></div>
        <div className="shell-metric"><dt>Shadow price</dt><dd className="font-mono">{usd(shadowPrice(usage))}</dd></div>
        <div className="shell-metric text-signal"><dt className="sr-only">Signals</dt><dd className="flex items-center gap-1.5"><Icon name="signal" />{count(signals)} {signals === 1 ? 'signal' : 'signals'}</dd></div>
      </dl>
      <div className="top-actions flex shrink-0 items-center">
        <div className="shell-ledger mr-1" aria-live="polite"><Ledger api={api} retryVersion={retryVersion} helloVersion={helloVersion} /></div>
        <Button size="sm" className={cn('approval-counter', Boolean(first) && 'text-warn')} disabled={!first}
          aria-label={count(pending.length) + ' pending ' + approvalLabel} title={first ? 'Focus earliest pending approval' : 'No pending approvals'}
          onClick={() => { if (first) focusApproval(first) }}>
          <Icon name="clock" />{count(pending.length)}<span className="approval-counter-label">{approvalLabel}</span>
        </Button>
        <ThemeButton />
        <CommandPalette newTask={newTask} compare={compare} />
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
