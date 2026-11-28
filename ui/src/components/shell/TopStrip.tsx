import { useEffect, useState } from 'react'
import type { Api, AuditResult } from '../../api/client.ts'
import { cacheHitPercent, pendingApprovals, shadowPrice } from '../../state/selectors.ts'
import { useStore } from '../../state/store.ts'
import { Button } from '../primitives/Button.tsx'
import { Chip } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { ThemeButton } from './ThemeButton.tsx'

const count = new Intl.NumberFormat()
const percent = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })
const usd = new Intl.NumberFormat('en-US', {
  style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: 4,
})

function useScenarioAudit(api: Api, seq: number | undefined) {
  const [audit, setAudit] = useState<AuditResult | null>()
  useEffect(() => {
    if (!seq) return
    const controller = new AbortController()
    void api.verify(controller.signal).then(
      (result) => { if (!controller.signal.aborted) setAudit(result) },
      () => { if (!controller.signal.aborted) setAudit(null) },
    )
    return () => controller.abort()
  }, [api, seq])
  return audit
}

interface TopStripProps {
  api: Api
  demo: boolean
  sidebar: boolean
  inspector: boolean
  toggleSidebar: () => void
  toggleInspector: () => void
}

export function TopStrip({ api, demo, sidebar, inspector, toggleSidebar, toggleInspector }: TopStripProps) {
  const connection = useStore((state) => state.connection)
  const usage = useStore((state) => state.usage)
  const approvals = useStore((state) => pendingApprovals(state).length)
  const ledger = useStore((state) => state.ledger)
  const audit = useScenarioAudit(api, demo ? ledger.seq : undefined)

  return (
    <header className="workspace-top">
      <div className="flex min-w-0 items-center gap-2.5">
        <Button variant="ghost" size="sm" className="pane-toggle" onClick={toggleSidebar}
          aria-label={sidebar ? 'Collapse tasks' : 'Expand tasks'} aria-expanded={sidebar} aria-controls="workspace-sidebar" title="Toggle tasks ([)">
          <Icon name="sidebar" size={20} />
        </Button>
        <span className="flex items-center gap-1.5 whitespace-nowrap font-semibold"><Icon name="workspace" />AMASE</span>
        {demo && <Chip>DEMO DATA</Chip>}
      </div>
      <dl className="shell-metrics flex items-center gap-5 text-xs">
        <div className="shell-metric"><dt>Stream</dt><dd>{connection.status === 'online' ? demo ? 'Demo' : 'Live' : connection.status}</dd></div>
        <div className="shell-metric"><dt>Tokens</dt><dd className="font-mono">{count.format(usage.input)} / {count.format(usage.output)}</dd></div>
        <div className="shell-metric"><dt>Cache hit</dt><dd className="font-mono">{percent.format(cacheHitPercent(usage))}%</dd></div>
        <div className="shell-metric"><dt>Shadow price</dt><dd className="font-mono">{usd.format(shadowPrice(usage))}</dd></div>
        {demo && <div className="shell-metric">
          <dt>Ledger</dt>
          <dd title={audit?.error ?? audit?.tip}>
            {audit ? <Chip tone={audit.ok ? 'ok' : 'deny'}>{audit.ok ? audit.records + ' verified' : 'Chain broken'}</Chip>
              : audit === null ? 'Unavailable' : 'Verifying…'}
          </dd>
        </div>}
      </dl>
      <div className="flex items-center gap-1">
        {approvals > 0 && <Chip tone="warn" className="hidden min-[480px]:inline-flex"><Icon name="clock" />{approvals} pending</Chip>}
        <ThemeButton />
        <Button variant="ghost" size="sm" className="pane-toggle" onClick={toggleInspector}
          aria-label={inspector ? 'Close inspector' : 'Open inspector'} aria-expanded={inspector} aria-controls="workspace-inspector" title="Toggle inspector (])">
          <Icon name="inspector" size={20} />
        </Button>
      </div>
    </header>
  )
}
