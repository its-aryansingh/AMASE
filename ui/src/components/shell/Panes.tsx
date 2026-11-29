import type { ProjectedTask, TimelineItem } from '../../state/model.ts'
import { useStore } from '../../state/store.ts'
import { groupTimelineByTurn, turnKey } from '../../state/timeline.ts'
import { Chip } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { harnessIcon } from './format.ts'

export function TimelinePane({ task }: { task?: ProjectedTask }) {
  const connection = useStore((state) => state.connection)
  const recovery = useStore((state) => state.recovery)
  const items = useStore((state) => task && state.timelines.get(task.id))
  const turn = task?.turns.at(-1)
  const currentItems = turn && items && groupTimelineByTurn(items).turns.get(turnKey(turn.session, turn.n))
  const recentText = currentItems?.findLast((item): item is Extract<TimelineItem, { kind: 'event' }> => item.kind === 'event' && item.event.type === 'AssistantText')
  const event = recentText?.event

  return (
    <main className="workspace-main" id="workspace-main" tabIndex={-1}>
      <div className="workspace-timeline">
        {recovery && <p className="mb-4 rounded-md border border-warn-line bg-warn-bg p-3 text-warn">
          Recovered after an unclean shutdown. {recovery.interrupted_turns ?? 0} interrupted turns, {recovery.expired_approvals ?? 0} expired approvals.
          {recovery.possible_receipt_gap && ' The receipts ledger may have a gap.'}
        </p>}
        {task && <>
          <div className="flex items-center gap-2 text-xs text-fg-2"><Icon name={harnessIcon(task.harness)} />{task.harness}<Icon name="chevron" />Timeline</div>
          <h1 className="mt-2 break-words text-lg font-semibold">{task.prompt}</h1>
          <div className="mt-5 grid gap-2 rounded-lg border border-line bg-bg-1 p-4">
            {turn ? <div className="flex flex-wrap items-center gap-2">
              <span className="font-semibold">Turn {turn.n}</span><Chip>{turn.status}</Chip>
              <span className="text-xs text-fg-2">{items?.length ?? 0} timeline items</span>
            </div> : <p className="text-fg-2">This task has no turns.</p>}
            {event?.type === 'AssistantText' &&
              <p className="whitespace-pre-wrap break-words text-fg-2">{event.data.text}</p>}
          </div>
        </>}
        {!task && connection.status === 'online' && <>
          <h1 className="text-lg font-semibold">No tasks yet</h1>
          <p className="mt-2 text-fg-2">Run <code>amase demo &lt;dir&gt;</code> to create a demo workspace.</p>
        </>}
      </div>
    </main>
  )
}
