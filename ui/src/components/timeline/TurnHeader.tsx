import { cn } from '../../lib/cn.ts'
import type { ProjectedTurn } from '../../state/model.ts'
import { Chip } from '../primitives/Chip.tsx'
import type { ChipTone } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { duration, usd } from '../shell/format.ts'

const states: Record<string, { label: string; tone: ChipTone }> = {
  running: { label: 'Working', tone: 'info' },
  ok: { label: 'OK', tone: 'ok' },
  error: { label: 'Error', tone: 'deny' },
  interrupted: { label: 'Interrupted', tone: 'neutral' },
  canceled: { label: 'Canceled', tone: 'neutral' },
}

export function TurnHeader({ turn, id }: { turn: ProjectedTurn; id: string }) {
  const status = states[turn.status]
  return (
    <header className="turn-header">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
        <h2 id={id} className="font-semibold">Turn {turn.n}</h2>
        <Chip tone={status?.tone}>{status?.label ?? turn.status}</Chip>
        {turn.status !== 'running' && turn.duration_ms !== undefined && Number.isFinite(turn.duration_ms) && turn.duration_ms > 0 && (
          <span className="font-mono text-fg-2">{duration(turn.duration_ms)}</span>
        )}
        {turn.cost_usd !== undefined && <span className="flex gap-1.5 text-xs text-fg-2">
          <span>Shadow price</span><code className="text-fg-1">{usd(turn.cost_usd)}</code>
        </span>}
        <span className="turn-checkpoints">
          {['pre', 'post', 'post-crash'].map((phase) => {
            const sha = turn.checkpoints?.[phase]
            return sha && <code key={phase} title={sha}>{phase} {sha.slice(0, 7)}</code>
          })}
        </span>
      </div>
      {turn.prompt && <details className="turn-prompt">
        <summary aria-label="Toggle full turn prompt" className="flex list-none items-start gap-1.5">
          <Icon name="chevron" className={cn('prompt-chevron mt-0.5 text-fg-2')} />
          <span className="turn-prompt-content">{turn.prompt}</span>
        </summary>
      </details>}
    </header>
  )
}
