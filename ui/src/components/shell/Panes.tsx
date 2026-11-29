import type { Connection, ProjectedTask, TimelineItem } from '../../state/model.ts'
import { taskChip } from '../../state/selectors.ts'
import type { TaskChip } from '../../state/selectors.ts'
import { useStore } from '../../state/store.ts'
import { groupTimelineByTurn, turnKey } from '../../state/timeline.ts'
import { cn } from '../../lib/cn.ts'
import { Chip } from '../primitives/Chip.tsx'
import type { ChipTone } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Spinner } from '../primitives/Spinner.tsx'

const chipTones: Record<TaskChip, ChipTone> = {
  'Needs approval': 'warn', Working: 'info', Signal: 'signal', Error: 'deny',
  Interrupted: 'neutral', Green: 'ok', Idle: 'neutral',
}

function harnessIcon(harness: string) {
  return harness === 'claude' || harness === 'codex' || harness === 'acp' ? harness : 'terminal'
}

export function Sidebar({ wide, selected, select }: { wide: boolean; selected?: string; select: (id: string) => void }) {
  const tasks = useStore((state) => state.tasks)
  const repos = useStore((state) => state.repos)
  const statuses = useStore((state) => new Map([...state.tasks].map(([key, task]) => [key, taskChip(state, task)])))
  const connecting = useStore((state) => state.connection.status === 'connecting' || state.connection.status === 'replaying')

  return (
    <aside className="workspace-sidebar" aria-label="Tasks" id="workspace-sidebar">
      <h2 className={cn(wide ? 'pane-heading font-semibold' : 'sr-only')}>Tasks</h2>
      {wide && !connecting && repos.size === 0 && <p className="px-3 py-4 text-fg-2">Register a repo with <code>amase serve --repo &lt;dir&gt;</code>.</p>}
      {wide && !connecting && repos.size > 0 && tasks.size === 0 && <p className="px-3 py-4 text-fg-2">No tasks in this workspace.</p>}
      <ul className={cn('grid gap-1 p-1.5', wide && 'p-2')}>
        {[...tasks.values()].map((task) => {
          const status = statuses.get(task.id) ?? 'Idle'
          return (
            <li key={task.id}>
              <button type="button" onClick={() => select(task.id)} aria-current={selected === task.id ? 'true' : undefined}
                aria-label={wide ? undefined : task.prompt + ', ' + task.harness} title={wide ? undefined : task.prompt}
                className={cn('flex w-full min-w-0 gap-2 rounded-md border border-transparent hover:bg-bg-3',
                  selected === task.id && 'border-line bg-bg-2', wide ? 'items-start p-2 text-left' : 'h-9 items-center justify-center')}>
                <Icon name={harnessIcon(task.harness)} className={cn(wide && 'mt-0.5')} />
                {wide && <span className="grid min-w-0 flex-1 gap-1">
                  <span className="truncate font-medium" title={task.prompt}>{task.prompt}</span>
                  <span className="flex flex-wrap items-center gap-1.5 text-xs text-fg-2">{task.harness} <Chip tone={chipTones[status]}>{status}</Chip></span>
                </span>}
              </button>
            </li>
          )
        })}
      </ul>
    </aside>
  )
}

function ConnectionState({ connection }: { connection: Connection }) {
  if (connection.status === 'connecting') return <Spinner label="Connecting to the event stream…" />
  if (connection.status === 'replaying') return <Spinner label={'Replaying events (' + connection.received + ' / ' + connection.target + ')'} />
  if (connection.status === 'retrying') return <p role="status" className="text-warn">{connection.message} Reconnecting automatically…</p>
  if (connection.status === 'failed') return <p role="alert" className="text-deny">{connection.message}</p>
  return null
}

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
        <ConnectionState connection={connection} />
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

export function InspectorPane({ open, task }: { open: boolean; task?: ProjectedTask }) {
  return (
    <aside className="workspace-inspector" aria-labelledby="inspector-heading" id="workspace-inspector" hidden={!open}>
      <h2 className="pane-heading font-semibold" id="inspector-heading">Inspector</h2>
      {task ? <dl className="grid gap-4 p-4">
        <div><dt className="mb-1 text-xs text-fg-2">Task</dt><dd className="break-all font-mono">{task.id}</dd></div>
        {task.branch && <div><dt className="mb-1 text-xs text-fg-2">Branch</dt><dd className="flex items-start gap-1.5 break-all font-mono"><Icon name="git-branch" />{task.branch}</dd></div>}
        {task.model && <div><dt className="mb-1 text-xs text-fg-2">Model</dt><dd>{task.model}</dd></div>}
      </dl> : <p className="p-4 text-fg-2">Select a task to see its details.</p>}
    </aside>
  )
}
