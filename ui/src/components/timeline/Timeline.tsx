import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import type { Api } from '../../api/client.ts'
import type { ProjectedTask, TimelineItem } from '../../state/model.ts'
import { eligibleRepos } from '../../state/selectors.ts'
import { useStore } from '../../state/store.ts'
import { groupTimelineByTurn, turnKey } from '../../state/timeline.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { count, harnessIcon, repoName } from '../shell/format.ts'
import { findApproval, useApprovalKeys } from './approvalFocus.ts'
import { Composer } from './Composer.tsx'
import { EmptyState } from './EmptyState.tsx'
import { RecoveryBanner } from './RecoveryBanner.tsx'
import { TurnControlsContext, useTurnControls } from './turnControls.ts'
import { TimelineEntries, TurnSection } from './TurnSection.tsx'
import { useFollowTail } from './useFollowTail.ts'

const emptyItems: readonly TimelineItem[] = []

function DroppedEvents() {
  const dropped = useStore((state) => state.dropped.get('low') ?? 0)
  return dropped > 0 ? <p role="status" className="timeline-marker border-warn-line bg-warn-bg text-warn">
    <Icon name="alert" />{count(dropped)} low-priority {dropped === 1 ? 'event' : 'events'} dropped
  </p> : null
}

function TaskTimeline({ task, api, approvalFocus, newTask, recoveryBanner, compare }: {
  task: ProjectedTask
  api: Api
  approvalFocus?: { id: string }
  newTask: () => void
  recoveryBanner: ReactNode
  compare: (group: string) => void
}) {
  const controls = useTurnControls(api, task)
  const items = useStore((state) => state.timelines.get(task.id)) ?? emptyItems
  const repo = useStore((state) => state.repos.get(task.repo_id))
  const groups = useMemo(() => groupTimelineByTurn(items), [items])
  const known = useMemo(() => new Set(task.turns.map((turn) => turnKey(turn.session, turn.n))), [task.turns])
  const follow = useFollowTail()
  const { scroll, reveal } = follow
  const lastFocus = useRef<typeof approvalFocus>(undefined)
  useApprovalKeys(task.id, scroll)

  useLayoutEffect(() => {
    if (!approvalFocus || approvalFocus === lastFocus.current || !scroll.current) return
    const target = findApproval(scroll.current, approvalFocus.id)
    if (!target) return
    lastFocus.current = approvalFocus
    reveal(target)
  }, [approvalFocus, items, reveal, scroll])

  return (
    <TurnControlsContext value={controls}>
      <header className="timeline-task">
        <div className="flex min-w-0 items-center gap-2 text-xs text-fg-2">
          <Icon name={harnessIcon(task.harness)} />{task.harness}
          {repo && <><Icon name="chevron" /><span className="truncate" title={repo}>{repoName(repo)}</span></>}
          {task.group && <Button className="ml-auto" size="sm" onClick={() => { if (task.group) compare(task.group) }}>Compare</Button>}
        </div>
        <h1 className="timeline-task-title mt-1.5 text-xl leading-snug font-semibold wrap-anywhere" title={task.prompt}>{task.prompt}</h1>
      </header>
      <div className="timeline-viewport">
        <div className="timeline-scroll" ref={scroll} onScroll={follow.onScroll} tabIndex={0} role="region" aria-label="Task journal">
          <div className="workspace-timeline timeline-content pt-1" ref={follow.content}>
            {recoveryBanner}
            <DroppedEvents />
            {task.turns.length === 0 && <EmptyState state="no-turns" newTask={newTask} />}
            {task.turns.map((turn) => {
              const key = turnKey(turn.session, turn.n)
              return <TurnSection api={api} turn={turn} key={key} items={groups.turns.get(key) ?? emptyItems} worktree={task.worktree} />
            })}
            <TimelineEntries api={api} items={groups.unscoped} worktree={task.worktree} />
            {[...groups.turns].filter(([key]) => !known.has(key)).map(([key, entries]) => (
              <TimelineEntries key={key} api={api} items={entries} worktree={task.worktree} />
            ))}
          </div>
        </div>
        {!follow.following && <Button className="timeline-jump" size="sm" onClick={() => {
          follow.jump()
          scroll.current?.focus({ preventScroll: true })
        }}><Icon name="chevron" className="rotate-90" />Jump to latest</Button>}
      </div>
      <Composer api={api} task={task} />
    </TurnControlsContext>
  )
}

export function Timeline({ task, api, newTask, waitingForTask, approvalFocus, inert, compare }: {
  task?: ProjectedTask
  api: Api
  newTask: () => void
  inert: boolean
  waitingForTask: boolean
  approvalFocus?: { id: string }
  compare: (group: string) => void
}) {
  const connection = useStore((state) => state.connection.status)
  const hasEligibleRepo = useStore((state) => eligibleRepos(state).size > 0)
  const [dismissedRecovery, setDismissedRecovery] = useState<number>()
  const recoveryBanner = <RecoveryBanner dismissed={dismissedRecovery} dismiss={setDismissedRecovery} />
  const emptyMode = connection === 'connecting' || connection === 'replaying' ? 'loading'
    : connection !== 'online' ? 'offline' : waitingForTask ? 'waiting'
    : hasEligibleRepo ? 'no-tasks' : 'no-repos'

  return (
    <main className="workspace-main" id="workspace-main" tabIndex={-1} inert={inert}>
      {task ? <TaskTimeline key={task.id} task={task} api={api} newTask={newTask} approvalFocus={approvalFocus}
        recoveryBanner={recoveryBanner} compare={compare} /> :
        <div className="timeline-scroll" tabIndex={0} role="region" aria-label="Task journal">
          <div className="workspace-timeline timeline-content">
            {recoveryBanner}
            <DroppedEvents />
            <EmptyState state={emptyMode} newTask={newTask} />
          </div>
        </div>}
    </main>
  )
}
