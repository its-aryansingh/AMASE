import { useCallback, useEffect, useLayoutEffect, useState } from 'react'
import type { Api } from '../../api/client.ts'
import type { CompareTaskResult } from '../../api/types.ts'
import { registerKey } from '../../lib/keys.ts'
import type { ProjectedApproval } from '../../state/model.ts'
import { useStore } from '../../state/store.ts'
import { Inspector } from '../inspector/Inspector.tsx'
import { CompareView } from '../compare/CompareView.tsx'
import { NewTaskSheet } from '../sidebar/NewTaskSheet.tsx'
import { Sidebar } from '../sidebar/Sidebar.tsx'
import { ConnectionBanner } from './ConnectionBanner.tsx'
import { Timeline } from '../timeline/Timeline.tsx'
import { ApprovalAnnouncements } from '../timeline/ApprovalAnnouncements.tsx'
import { TopStrip } from './TopStrip.tsx'
import { useCommandsDisabledReason } from './commandState.ts'
import { usePanes } from './usePanes.ts'

interface AppShellProps {
  demo: boolean
  startInCompare: boolean
  api: Api
  retryVersion: number
  helloVersion: number
  retry: () => void
}

type PaneMode = { kind: 'task'; id?: string } | {
  kind: 'compare'; group: string; expected?: readonly CompareTaskResult[]
}

export function AppShell({ demo, startInCompare, api, retryVersion, helloVersion, retry }: AppShellProps) {
  const panes = usePanes(startInCompare)
  const { narrow, showSidebar, closeSidebar, closeInspector, inspectorDrawer } = panes
  const sidebarDrawer = narrow && showSidebar
  const [selected, select] = useState<string>()
  const [mode, setMode] = useState<PaneMode>()
  const [waitingGroup, setWaitingGroup] = useState<string>()
  const [newTaskOpen, setNewTaskOpen] = useState(false)
  const [approvalFocus, setApprovalFocus] = useState<{ id: string }>()
  const task = useStore((state) => selected === undefined ? state.tasks.values().next().value : state.tasks.get(selected))
  const activeMode = mode ?? (startInCompare && task?.group ? { kind: 'compare', group: task.group } : { kind: 'task' })
  const { showInspector } = panes
  const commandsDisabledReason = useCommandsDisabledReason()

  const newTask = useCallback(() => setNewTaskOpen(true), [])
  useEffect(() => registerKey('n', newTask, { when: () => !commandsDisabledReason }), [newTask, commandsDisabledReason])

  const drawer = sidebarDrawer ? 'sidebar' : inspectorDrawer ? 'inspector' : undefined
  useLayoutEffect(() => {
    if (drawer) document.getElementById('workspace-' + drawer)?.focus({ preventScroll: true })
  }, [drawer])
  useEffect(() => {
    if (!waitingGroup) return
    const timer = window.setTimeout(() => setWaitingGroup(undefined), 3000)
    return () => window.clearTimeout(timer)
  }, [waitingGroup])

  function dismissDrawer() {
    if (drawer === 'sidebar') closeSidebar()
    if (drawer === 'inspector') closeInspector()
    document.querySelector<HTMLButtonElement>('[aria-controls="workspace-' + drawer + '"]')?.focus()
  }

  const selectTask = useCallback((id: string, focusTimeline = true) => {
    select(id)
    setMode({ kind: 'task', id })
    setApprovalFocus(undefined)
    if (sidebarDrawer) {
      closeSidebar()
      if (focusTimeline) requestAnimationFrame(() => document.getElementById('workspace-main')?.focus({ preventScroll: true }))
    }
  }, [closeSidebar, sidebarDrawer])

  const openTask = useCallback((id: string) => {
    selectTask(id)
    requestAnimationFrame(() => document.getElementById('workspace-main')?.focus({ preventScroll: true }))
  }, [selectTask])

  const openComparison = useCallback((group: string, expected?: readonly CompareTaskResult[]) => {
    setMode({ kind: 'compare', group, expected })
    setWaitingGroup(expected ? group : undefined)
    if (sidebarDrawer) closeSidebar()
    if (panes.showInspector) closeInspector()
    requestAnimationFrame(() => document.getElementById('workspace-main')?.focus({ preventScroll: true }))
  }, [closeInspector, closeSidebar, panes.showInspector, sidebarDrawer])

  function focusApproval(approval: ProjectedApproval) {
    selectTask(approval.task, false)
    if (inspectorDrawer) closeInspector()
    setApprovalFocus({ id: approval.id })
  }

  return (
    <div className="workspace-shell"
      data-sidebar={showSidebar ? 'wide' : 'rail'} data-inspector={showInspector ? 'open' : 'closed'}>
      <a href="#workspace-main" className="sr-only z-10 focus:not-sr-only focus:absolute focus:top-1 focus:left-1 focus:rounded-md focus:bg-bg-1 focus:px-3 focus:py-1">
        Skip to main content
      </a>
      <TopStrip api={api} demo={demo} retryVersion={retryVersion} helloVersion={helloVersion} sidebar={showSidebar} inspector={showInspector}
        toggleSidebar={panes.toggleSidebar} toggleInspector={panes.toggleInspector} focusApproval={focusApproval}
        newTask={commandsDisabledReason ? undefined : newTask}
        compare={task?.group ? () => { if (task.group) openComparison(task.group) } : undefined} />
      <ConnectionBanner retry={retry} />
      <Sidebar wide={showSidebar} selected={task?.id} selectedGroup={activeMode.kind === 'compare' ? activeMode.group : undefined}
        select={selectTask} newTask={newTask} compare={openComparison} />
      {drawer && <button type="button" className="workspace-scrim" tabIndex={-1}
        onClick={dismissDrawer} aria-label={sidebarDrawer ? 'Close task drawer' : 'Close inspector drawer'} />}
      {activeMode.kind === 'compare'
        ? <CompareView api={api} group={activeMode.group} expected={activeMode.expected} waiting={waitingGroup === activeMode.group}
          inert={inspectorDrawer || sidebarDrawer} openTask={openTask} reviewApproval={focusApproval} />
        : <Timeline task={task} api={api} newTask={newTask} approvalFocus={approvalFocus} inert={inspectorDrawer || sidebarDrawer}
          compare={openComparison} waitingForTask={activeMode.id !== undefined && task === undefined} />}
      <ApprovalAnnouncements />
      <Inspector api={api} open={showInspector} task={task} />
      <NewTaskSheet open={newTaskOpen} api={api} compareEnabled={demo} close={() => setNewTaskOpen(false)} compared={(result) => {
        const id = result.tasks.find((entry) => entry.task_id)?.task_id
        if (id) select(id)
        openComparison(result.group, result.tasks)
        setNewTaskOpen(false)
      }} created={(id) => {
        selectTask(id)
        setNewTaskOpen(false)
      }} />
    </div>
  )
}
