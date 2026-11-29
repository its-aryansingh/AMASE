import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { Spinner } from '../primitives/Spinner.tsx'

export function EmptyState({ state, newTask }: {
  state: 'loading' | 'no-tasks' | 'no-turns' | 'offline' | 'waiting'
  newTask: () => void
}) {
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
  return <div className="timeline-empty">
    <span className="timeline-empty-icon"><Icon name="workspace" size={20} /></span>
    <h1 className="text-lg font-semibold">No tasks yet</h1>
    <p className="text-fg-2">Run <code>amase demo &lt;dir&gt;</code> to create a demo workspace.</p>
    <Button className="mt-2" variant="primary" onClick={newTask} aria-keyshortcuts="n">
      <Icon name="plus" /> New task <Kbd>n</Kbd>
    </Button>
  </div>
}
