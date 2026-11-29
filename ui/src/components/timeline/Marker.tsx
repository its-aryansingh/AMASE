import { cn } from '../../lib/cn.ts'
import type { TimelineEvent } from '../../state/model.ts'
import { Icon } from '../primitives/Icon.tsx'
import { count } from '../shell/format.ts'

export function Marker({ event }: { event: TimelineEvent }) {
  switch (event.type) {
    case 'PinInjected':
      return <div className={cn('timeline-marker border-pin-line bg-pin-bg text-pin')} data-event="pin">
        <Icon name="pin" /><span>Context compacted · pin re-injected · sha256:{event.data.bundle_sha256.slice(0, 12)} · ~{count(event.data.tokens_est)} tok</span>
      </div>
    case 'GovernorSignal': {
      const { kind, detail, mode, steps, tokens } = event.data
      const summary = detail || [
        steps === undefined ? '' : count(steps) + ' steps',
        tokens === undefined ? '' : count(tokens) + ' tok',
      ].filter(Boolean).join(', ')
      return <div className={cn('timeline-marker border-signal-line bg-signal-bg text-signal')}>
        <Icon name="signal" /><span>{kind}{summary && ' · ' + summary} · mode {mode}</span>
      </div>
    }
    case 'CheckpointSaved':
      return <div className="checkpoint-marker" title={event.data.commit}>
        <Icon name="git-commit" /><code>{event.data.phase} {event.data.commit.slice(0, 7)}</code>
      </div>
    case 'RewindPerformed': {
      const { restored, removed } = event.data
      return <div className="timeline-marker">
        <Icon name="rewind" /><span>Rewind · {count(restored?.length ?? 0)} restored · {count(removed?.length ?? 0)} removed</span>
      </div>
    }
    case 'CriticReport': return <div className="timeline-marker"><Icon name="file" />Critic report recorded</div>
    case 'SessionEnded':
      return <p role="status" className="workspace-error"><span className="font-semibold">Session ended</span>{event.data.reason && ' · ' + event.data.reason}</p>
    default: return null
  }
}
