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

export function TimelineEntries({ api, items, streaming = false, headerPre, worktree }: {
  api: Api; items: readonly TimelineItem[]; streaming?: boolean; headerPre?: string; worktree?: string
}) {
  const last = streaming ? items.findLast((item) => item.kind === 'event' && item.event.type === 'AssistantText') : undefined
  return items.filter(canRender).map((item, index) => {
    if (item.kind === 'tool') return <ToolCard id={item.key} key={'tool-' + item.key} api={api} worktree={worktree} />
    const { event } = item
    if (event.type === 'AssistantText') return <TextBlock key={event.seq} text={event.data.text} streaming={item === last} />
    if (index === 0 && event.type === 'CheckpointSaved' && event.data.phase === 'pre' && event.data.commit === headerPre) return null
    return <Marker key={event.seq} event={event} />
  })
}

export function TurnSection({ api, items, turn, worktree }: {
  api: Api; items: readonly TimelineItem[]; turn: ProjectedTurn; worktree?: string
}) {
  const id = useId()
  return (
    <section className="timeline-turn" aria-labelledby={id}>
      <TurnHeader id={id} turn={turn} />
      <TimelineEntries api={api} items={items} streaming={turn.status === 'running'} headerPre={turn.checkpoints?.pre} worktree={worktree} />
      {turn.status === 'running' && !items.some((item) => item.kind === 'event' && item.event.type === 'AssistantText') &&
        <TextBlock text="" streaming />}
      {turn.status === 'error' && <p role="status" className="workspace-error">
        <span className="font-semibold">Turn failed</span>{turn.stop_reason && ' · ' + turn.stop_reason}
      </p>}
      {turn.status === 'interrupted' && turn.stop_reason && <p className="text-xs text-fg-2">Interrupted · <code>{turn.stop_reason}</code></p>}
    </section>
  )
}
