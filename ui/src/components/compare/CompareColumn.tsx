import type { Api } from '../../api/client.ts'
import { commandPreview } from '../../lib/compareCommand.ts'
import type { CompareMetrics, ValueMarker } from '../../state/compareMetrics.ts'
import type { ProjectedApproval, ProjectedTask } from '../../state/model.ts'
import { Button } from '../primitives/Button.tsx'
import { Chip } from '../primitives/Chip.tsx'
import type { ChipTone } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { useCommandsDisabledReason } from '../shell/commandState.ts'
import { count, decimal, duration, harnessIcon, usd } from '../shell/format.ts'
import { useTurnControls } from '../timeline/TurnControls.tsx'
import { agentLabel } from './agentLabel.ts'
import { useCompareDiffs } from './useCompareDiffs.ts'

const tones: Record<CompareMetrics['status'], ChipTone> = {
  'Needs approval': 'warn', Working: 'info', Done: 'ok', Error: 'deny',
  Interrupted: 'neutral', Signal: 'signal', Idle: 'neutral',
}

export function CompareColumn({ task, metrics, markers, api, openTask, reviewApproval }: {
  task: ProjectedTask
  metrics: CompareMetrics
  markers: readonly ValueMarker[]
  api: Api
  openTask: (id: string) => void
  reviewApproval: (approval: ProjectedApproval) => void
}) {
  const label = agentLabel(task.harness, task.agent)
  const controls = useTurnControls(api, task, false)
  const disabledReason = useCommandsDisabledReason()
  const files = useCompareDiffs(api, task)
  const { tools, tokens, lastTest, pending } = metrics
  const missingPrice = task.harness === 'codex' ? 'Codex does not report a price' : 'No price reported by ' + label

  return (
    <li className="compare-card">
      <header className="compare-agent">
        <span className="task-harness" aria-hidden="true"><Icon name={harnessIcon(task.harness)} size={20} /></span>
        <div className="min-w-0">
          <h2 className="truncate text-base font-semibold">{label}</h2>
          <p className="truncate font-mono text-fg-2" title={task.model}>{task.model || 'Default model'}</p>
        </div>
        <span className="compare-status" aria-live="polite" aria-atomic="true">
          <span className="sr-only">{label} </span><Chip tone={tones[metrics.status]}>{metrics.status}</Chip>
        </span>
      </header>
      <dl className="compare-metrics">
        <div><dt>Steps</dt><dd>{count(tools.requested)}</dd></div>
        <div><dt>Turns</dt><dd>{count(metrics.turns)}</dd></div>
        <div><dt>Duration</dt><dd>{duration(metrics.durationMs)}</dd></div>
        <div><dt>Tokens in / out</dt><dd>{count(tokens.input)} / {count(tokens.output)}</dd></div>
        <div><dt>Cache hit</dt><dd>{decimal(tokens.cacheHitPct)}%</dd></div>
        <div><dt>Shadow price</dt>{metrics.shadowUsd === undefined
          ? <dd className="text-fg-2" title={missingPrice}>not reported</dd>
          : <dd>{usd(metrics.shadowUsd)}</dd>}
        </div>
      </dl>
      {markers.length > 0 && <ul className="compare-markers" aria-label="Comparison markers">
        {markers.map((marker) => <li key={marker}><Chip tone={marker === 'exit 0' ? 'ok' : 'info'}>{marker}</Chip></li>)}
      </ul>}
      <section className="compare-section">
        <h3>Policy</h3>
        <ul className="compare-policy">
          <li><Chip tone="ok">{count(tools.allowed)} allowed</Chip></li>
          <li><Chip tone={tools.denied > 0 ? 'deny' : 'neutral'}>{count(tools.denied)} denied</Chip></li>
          <li><Chip tone={tools.human > 0 ? 'warn' : 'neutral'}>{count(tools.human)} approved by a human</Chip></li>
          <li><Chip>{count(tools.ungated)} ungated</Chip></li>
        </ul>
      </section>
      <section className="compare-section">
        <h3>Last test run</h3>
        {lastTest ? <div className="compare-test">
          <code className="min-w-0 truncate font-mono" title={lastTest.command}>{commandPreview(lastTest.command)}</code>
          <Chip tone={lastTest.isError ? 'deny' : 'ok'} title={lastTest.exitCode === undefined ? 'exit code not reported by ' + label : undefined}>
            {lastTest.exitCode === undefined ? (lastTest.isError ? 'error' : 'ok') : 'exit ' + lastTest.exitCode}
          </Chip>
        </div> : <p className="text-fg-2">No test run yet</p>}
      </section>
      <section className="compare-section">
        <h3>Files changed</h3>
        {files.changed > 0 && <details className="compare-files">
          <summary>
            <span>{count(files.changed)} {files.changed === 1 ? 'file' : 'files'}</span>
            <span className="text-allow">+{count(files.added)}</span><span className="text-deny">−{count(files.removed)}</span>
          </summary>
          <ul>{files.entries.map(({ path, added, removed }) => (
            <li key={path}>
              <code title={path}>{path}</code><span className="text-allow">+{count(added)}</span><span className="text-deny">−{count(removed)}</span>
            </li>
          ))}</ul>
        </details>}
        {files.loading && <p role="status" className="text-fg-2">Loading changes…</p>}
        {files.unavailable && <p className="text-fg-2">Some turn diffs are unavailable.</p>}
        {files.changed === 0 && !files.loading && !files.unavailable && <p className="text-fg-2">
          {metrics.running || !task.turns.length ? 'Changes appear when a turn finishes' : 'No files changed'}
        </p>}
      </section>
      <section className="compare-section compare-message">
        <h3>Last assistant message</h3>
        <p>{metrics.assistant || 'No assistant message yet'}</p>
      </section>
      <footer className="compare-actions">
        <Button size="sm" onClick={() => openTask(task.id)}>Open timeline</Button>
        {pending && <Button size="sm" variant="primary" onClick={() => reviewApproval(pending)}>Review approval</Button>}
        {controls.running && <Button size="sm" variant="ghost" onClick={controls.interrupt}
          disabled={controls.interrupting || Boolean(disabledReason)} title={disabledReason}>
          {controls.interrupting ? 'Interrupting…' : 'Interrupt'}
        </Button>}
      </footer>
    </li>
  )
}
