import type { Connection } from '../../state/model.ts'
import { useNow } from '../../state/now.tsx'
import { useStore } from '../../state/store.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Spinner } from '../primitives/Spinner.tsx'
import { count, relativeAge } from './format.ts'

function LastEventAge() {
  const now = useNow()
  const lastEvent = useStore((state) => state.lastEventAt)
  return <span>{lastEvent ? 'Last event: ' + relativeAge(now, lastEvent) : 'Waiting for first event'}</span>
}

function Reconnecting({ connection }: { connection: Extract<Connection, { status: 'retrying' }> }) {
  const now = useNow(250)
  const seconds = Math.max(0, Math.ceil((connection.retryAt - now) / 1000))
  return (
    <div className="connection-banner border-warn-line bg-warn-bg text-warn">
      <Icon name="alert" />
      <span role="status">{connection.message}</span>
      <span>Retry in {seconds}s · <LastEventAge /></span>
    </div>
  )
}

export function ConnectionBanner({ retry }: { retry: () => void }) {
  const connection = useStore((state) => state.connection)
  switch (connection.status) {
    case 'online': return null
    case 'retrying': return <Reconnecting connection={connection} />
    case 'connecting': return <div className="connection-banner"><Spinner label="Connecting to the event stream…" /></div>
    case 'replaying': return (
      <div className="connection-banner">
        <span role="status" className="text-info">Replaying {count(connection.received)} / {count(connection.target)} events</span>
        <progress aria-label="Event replay progress" className="replay-progress"
          value={connection.received} max={connection.target} />
      </div>
    )
    case 'failed': return (
      <div className="connection-banner border-deny-line bg-deny-bg text-deny">
        <Icon name="alert" />
        <span role="status">{connection.message}</span>
        <LastEventAge />
        {connection.reload
          ? <Button onClick={() => location.reload()} size="sm">Reload</Button>
          : <Button onClick={retry} size="sm">Retry</Button>}
      </div>
    )
  }
}
