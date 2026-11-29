import { useEffect, useMemo } from 'react'
import { cn } from '../../lib/cn.ts'
import { registerKey } from '../../lib/keys.ts'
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
import { groupTitle, sidebarGroups, sidebarTasks } from './taskGroups.ts'

export function Sidebar({ wide, selected, selectedGroup, select, newTask, compare }: {
  wide: boolean
  selected?: string
  selectedGroup?: string
  select: (id: string) => void
  newTask: () => void
  compare: (group: string) => void
}) {
  const tasks = useStore((state) => state.tasks)
  const repos = useStore((state) => state.repos)
  const availableRepos = useStore(eligibleRepos)
  const loading = useStore((state) => state.connection.status === 'connecting' || state.connection.status === 'replaying')
  const now = useNow(5000)
  const groups = useMemo(() => sidebarGroups(tasks.values()), [tasks])
  const ordered = useMemo(() => sidebarTasks(groups), [groups])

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
        <DisabledTooltip reason={wide ? notReadyReason : undefined} side="bottom" align="end">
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
            {group.map((entry) => {
              if (entry.kind === 'task') {
                const task = entry.task
                return <TaskRow key={task.id} task={task} wide={wide} current={!selectedGroup && selected === task.id} now={now} select={select} />
              }
              const first = entry.tasks[0]
              if (!first) return null
              const title = groupTitle(first)
              return <li className="sidebar-comparison" key={entry.id} data-current={selectedGroup === entry.id}>
                <div className={cn('sidebar-comparison-heading', !wide && 'justify-center')}>
                  {wide && <div className="min-w-0">
                    <p className="truncate font-semibold" title={title}>{title}</p>
                    <p className="text-xs text-fg-2">{entry.tasks.length} {entry.tasks.length === 1 ? 'agent' : 'agents'}</p>
                  </div>}
                  <Button size="sm" variant="ghost" aria-label={'Compare ' + title}
                    aria-current={selectedGroup === entry.id ? 'true' : undefined} title={'Compare ' + title}
                    onClick={() => compare(entry.id)}>{wide ? 'Compare' : <Icon name="compare" />}</Button>
                </div>
                <ul className={cn('grid gap-1', wide && 'sidebar-comparison-tasks')}>
                  {entry.tasks.map((task) => <TaskRow key={task.id} task={task} wide={wide}
                    current={!selectedGroup && selected === task.id} grouped now={now} select={select} />)}
                </ul>
              </li>
            })}
          </ul>
        </div>
      ))}
    </aside>
  )
}
