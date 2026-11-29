import { useEffect, useMemo } from 'react'
import { cn } from '../../lib/cn.ts'
import { registerKey } from '../../lib/keys.ts'
import type { ProjectedTask } from '../../state/model.ts'
import { useNow } from '../../state/now.tsx'
import { eligibleRepos } from '../../state/selectors.ts'
import { useStore } from '../../state/store.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { DisabledTooltip } from '../primitives/Tooltip.tsx'
import { useCommandsDisabledReason } from '../shell/commandState.ts'
import { repoName } from '../shell/format.ts'
import { TaskRow } from './TaskRow.tsx'

function groupTasks(tasks: ReadonlyMap<string, ProjectedTask>) {
  const byRepo = new Map<string, ProjectedTask[]>()
  for (const task of tasks.values()) {
    const group = byRepo.get(task.repo_id)
    if (group) group.push(task)
    else byRepo.set(task.repo_id, [task])
  }
  return byRepo
}

export function Sidebar({ wide, selected, select, newTask }: {
  wide: boolean
  selected?: string
  select: (id: string) => void
  newTask: () => void
}) {
  const tasks = useStore((state) => state.tasks)
  const repos = useStore((state) => state.repos)
  const availableRepos = useStore(eligibleRepos)
  const loading = useStore((state) => state.connection.status === 'connecting' || state.connection.status === 'replaying')
  const now = useNow(5000)
  const groups = useMemo(() => groupTasks(tasks), [tasks])
  const ordered = useMemo(() => [...groups.values()].flat(), [groups])

  useEffect(() => {
    function move(step: number) {
      const index = ordered.findIndex((task) => task.id === selected)
      const next = ordered[index === -1 ? 0 : (index + step + ordered.length) % ordered.length]
      if (next) select(next.id)
    }
    const next = registerKey('j', () => move(1), { when: () => ordered.length > 1 })
    const previous = registerKey('k', () => move(-1), { when: () => ordered.length > 1 })
    return () => { next(); previous() }
  }, [ordered, select, selected])

  const showGroups = wide && (repos.size > 1 || groups.size > 1)
  const labels = tasks.size > 0 ? repos : availableRepos
  const onlyPath = labels.size === 1 ? labels.values().next().value : undefined
  const notReadyReason = useCommandsDisabledReason()
  return (
    <aside className="workspace-sidebar" aria-label="Tasks" id="workspace-sidebar" tabIndex={-1} aria-busy={loading && tasks.size === 0}>
      <div className={cn('pane-heading sidebar-heading', !wide && 'justify-center px-0')}>
        <h2 className={cn('font-semibold', !wide && 'sr-only')}>Tasks</h2>
        <DisabledTooltip reason={wide ? notReadyReason : undefined} side="bottom" align="start">
          {(describedby) => (
            <Button size="sm" variant="ghost" onClick={newTask} disabled={Boolean(notReadyReason)}
              className={cn('new-task-button', !wide && 'pane-toggle')} aria-label="New task" aria-keyshortcuts="n"
              aria-describedby={describedby} title={notReadyReason ?? 'New task (n)'}>
              <Icon name="plus" />{wide && <><span>New task</span><Kbd>n</Kbd></>}
            </Button>
          )}
        </DisabledTooltip>
      </div>
      {wide && onlyPath !== undefined && <div className="sidebar-repo" title={onlyPath}>
        <Icon name="folder" /><span className="truncate">{repoName(onlyPath)}</span>
      </div>}
      {loading && tasks.size === 0 && <div className="grid gap-1.5 p-2" aria-hidden="true">
        {[0, 1, 2].map((row) => <div className={cn('task-skeleton rounded-md bg-bg-2', wide ? 'h-14' : 'h-8')} key={row} />)}
      </div>}
      {wide && !loading && availableRepos.size === 0 && <p className="px-4 py-3 text-fg-2 wrap-anywhere">
        No repositories registered — start <code>amase serve --repo &lt;dir&gt;</code>.
      </p>}
      {wide && !loading && availableRepos.size > 0 && tasks.size === 0 && <p className="px-4 py-3 text-fg-2">No tasks in this workspace.</p>}
      {[...groups].map(([repo, group]) => (
        <div key={repo}>
          {showGroups && <h3 className="sidebar-repo" title={repos.get(repo) ?? repo}>
            <Icon name="folder" /><span className="truncate">{repoName(repos.get(repo) ?? repo)}</span>
          </h3>}
          <ul className={cn('grid gap-1 p-1.5', wide && 'px-2')}>
            {group.map((task) => <TaskRow key={task.id} task={task} wide={wide} current={selected === task.id} now={now} select={select} />)}
          </ul>
        </div>
      ))}
    </aside>
  )
}
