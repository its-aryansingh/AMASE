import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { Spinner } from '../primitives/Spinner.tsx'
import { DisabledTooltip } from '../primitives/Tooltip.tsx'
import { useCommandsDisabledReason } from '../shell/commandState.ts'

export function EmptyState({ state, newTask }: {
  state: 'loading' | 'no-repos' | 'no-tasks' | 'no-turns' | 'offline' | 'waiting'
  newTask: () => void
}) {
  const notReadyReason = useCommandsDisabledReason()
  if (state === 'loading' || state === 'waiting') return <div className="timeline-empty">
    <Spinner label={state === 'loading' ? 'Loading journal…' : 'Waiting for the task to appear in the journal…'} />
  </div>
  if (state === 'no-turns') return <div className="timeline-empty">
    <Icon name="terminal" size={20} /><h2 className="font-semibold">No turns yet</h2>
    <p className="text-fg-2">Use the composer to start a turn.</p>
  </div>
  if (state === 'offline') return <div className="timeline-empty">
    <Icon name="alert" size={20} /><h1 className="font-semibold">Waiting for the event stream</h1>
    <p className="text-fg-2">Tasks will appear when the workspace reconnects.</p>
  </div>
  if (state === 'no-repos') return <div className="timeline-empty">
    <span className="timeline-empty-icon"><Icon name="folder" size={20} /></span>
    <h1 className="text-lg font-semibold">No repositories registered</h1>
    <p className="text-fg-2 wrap-anywhere">Start <code>amase serve --repo &lt;dir&gt;</code>.</p>
  </div>
  return <div className="timeline-empty">
    <span className="timeline-empty-icon"><Icon name="workspace" size={20} /></span>
    <h1 className="text-lg font-semibold">No tasks yet</h1>
    <p className="flex flex-wrap items-center justify-center gap-x-2 gap-y-1 text-fg-2">
      Start one with{' '}
      <DisabledTooltip reason={notReadyReason}>
        {(describedby) => (
          <Button size="sm" variant="primary" onClick={newTask} disabled={Boolean(notReadyReason)}
            aria-keyshortcuts="n" aria-describedby={describedby} title={notReadyReason}>
            New task <Kbd aria-hidden="true">n</Kbd>
          </Button>
        )}
      </DisabledTooltip>
    </p>
  </div>
}
