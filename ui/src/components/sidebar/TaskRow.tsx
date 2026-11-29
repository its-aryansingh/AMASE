import { cn } from '../../lib/cn.ts'
import type { ProjectedTask } from '../../state/model.ts'
import { taskChip } from '../../state/selectors.ts'
import type { TaskChip } from '../../state/selectors.ts'
import { useStore } from '../../state/store.ts'
import { Chip } from '../primitives/Chip.tsx'
import { agentLabel } from '../compare/CompareColumn.tsx'
import type { ChipTone } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { harnessIcon, relativeAge } from '../shell/format.ts'

const tones: Record<TaskChip, ChipTone> = {
  'Needs approval': 'warn', Working: 'info', Signal: 'signal', Error: 'deny',
  Interrupted: 'neutral', Green: 'ok', Idle: 'neutral',
}

export function TaskRow({ task, wide, current, now, select, grouped }: {
  task: ProjectedTask
  wide: boolean
  current: boolean
  now: number
  select: (id: string) => void
  grouped?: boolean
}) {
  const status = useStore((state) => taskChip(state, task))
  const running = task.turns.at(-1)?.status === 'running'
  return (
    <li className="min-w-0">
      <button type="button" onClick={() => select(task.id)} aria-current={current ? 'true' : undefined}
        aria-label={wide ? undefined : [task.prompt, task.harness, status].join(', ')} title={task.prompt}
        className={cn('task-row', wide ? 'task-row-wide' : 'task-row-rail')}>
        <span className="task-harness">
          <Icon name={harnessIcon(task.harness)} size={16} />
          {!wide && running && <span className="task-activity" aria-hidden="true" />}
        </span>
        {wide && <span className="grid min-w-0 flex-1 gap-1.5">
          <span className="truncate font-medium">{grouped ? agentLabel(task.harness, task.agent) : task.prompt}</span>
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-fg-2">
            {!grouped && <span>{task.harness}</span>}
            <Chip tone={tones[status]}>{running && <span className="task-activity" aria-hidden="true" />}{status}</Chip>
            {task.createdAt && <time className="ml-auto whitespace-nowrap" dateTime={task.createdAt}
              title={new Date(task.createdAt).toLocaleString()}>{relativeAge(now, task.createdAt)}</time>}
          </span>
        </span>}
      </button>
    </li>
  )
}
