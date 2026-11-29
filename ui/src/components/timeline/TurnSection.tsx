import { useId } from 'react'
import type { Api } from '../../api/client.ts'
import type { ProjectedTurn, TimelineItem } from '../../state/model.ts'
import { Marker } from './Marker.tsx'
import { TextBlock } from './TextBlock.tsx'
import { ToolCard } from './ToolCard.tsx'
import { TurnHeader } from './TurnHeader.tsx'

function canRender(item: TimelineItem) {
  return item.kind === 'tool' || !['TurnStarted', 'TurnCompleted', 'ApprovalRequested', 'TurnInterrupted'].includes(item.event.type)
}

export function TimelineEntries({ api, items, streaming = false }: { api: Api; items: readonly TimelineItem[]; streaming?: boolean }) {
  const last = streaming ? items.findLast((item) => item.kind === 'event' && item.event.type === 'AssistantText') : undefined
  return items.filter(canRender).map((item) => {
    if (item.kind === 'tool') return <ToolCard id={item.key} key={'tool-' + item.key} api={api} />
    const { event } = item
    if (event.type === 'AssistantText') return <TextBlock key={event.seq} text={event.data.text} streaming={item === last} />
    return <Marker key={event.seq} event={event} />
  })
}

export function TurnSection({ api, items, turn }: { api: Api; items: readonly TimelineItem[]; turn: ProjectedTurn }) {
  const id = useId()
  return (
    <section className="timeline-turn" aria-labelledby={id}>
      <TurnHeader id={id} turn={turn} />
      <TimelineEntries api={api} items={items} streaming={turn.status === 'running'} />
      {turn.status === 'error' && <p className="workspace-error">
        <span className="font-semibold">Turn failed</span>{turn.stop_reason && ' · ' + turn.stop_reason}
      </p>}
      {turn.status === 'interrupted' && turn.stop_reason && <p className="text-xs text-fg-2">Interrupted · <code>{turn.stop_reason}</code></p>}
    </section>
  )
}
