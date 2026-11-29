import { useCallback, useEffect, useLayoutEffect, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { registerKey } from '../../lib/keys.ts'
import type { ProjectedApproval } from '../../state/model.ts'
import { useStore } from '../../state/store.ts'
import { Inspector } from '../inspector/Inspector.tsx'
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
  api: Api
  retryVersion: number
  helloVersion: number
  retry: () => void
}

export function AppShell({ demo, api, retryVersion, helloVersion, retry }: AppShellProps) {
  const panes = usePanes()
  const { narrow, showSidebar, closeSidebar, closeInspector, inspectorDrawer } = panes
  const sidebarDrawer = narrow && showSidebar
  const [selected, select] = useState<string>()
  const [newTaskOpen, setNewTaskOpen] = useState(false)
  const [approvalFocus, setApprovalFocus] = useState<{ id: string }>()
  const task = useStore((state) => selected === undefined ? state.tasks.values().next().value : state.tasks.get(selected))
  const commandsDisabledReason = useCommandsDisabledReason()

  const newTask = useCallback(() => setNewTaskOpen(true), [])
  useEffect(() => registerKey('n', newTask, { when: () => !commandsDisabledReason }), [newTask, commandsDisabledReason])

  const drawer = sidebarDrawer ? 'sidebar' : inspectorDrawer ? 'inspector' : undefined
  useLayoutEffect(() => {
    if (drawer) document.getElementById('workspace-' + drawer)?.focus({ preventScroll: true })
  }, [drawer])

  function dismissDrawer() {
    if (drawer === 'sidebar') closeSidebar()
    if (drawer === 'inspector') closeInspector()
    document.querySelector<HTMLButtonElement>('[aria-controls="workspace-' + drawer + '"]')?.focus()
  }

  const selectTask = useCallback((id: string, focusTimeline = true) => {
    select(id)
    setApprovalFocus(undefined)
    if (sidebarDrawer) {
      closeSidebar()
      if (focusTimeline) requestAnimationFrame(() => document.getElementById('workspace-main')?.focus({ preventScroll: true }))
    }
  }, [closeSidebar, sidebarDrawer])

  function focusApproval(approval: ProjectedApproval) {
    selectTask(approval.task, false)
    if (inspectorDrawer) closeInspector()
    setApprovalFocus({ id: approval.id })
  }

  return (
    <div className="workspace-shell"
      data-sidebar={showSidebar ? 'wide' : 'rail'} data-inspector={panes.showInspector ? 'open' : 'closed'}>
      <a href="#workspace-main" className="sr-only z-10 focus:not-sr-only focus:absolute focus:top-1 focus:left-1 focus:rounded-md focus:bg-bg-1 focus:px-3 focus:py-1">
        Skip to timeline
      </a>
      <TopStrip api={api} demo={demo} retryVersion={retryVersion} helloVersion={helloVersion} sidebar={showSidebar} inspector={panes.showInspector}
        toggleSidebar={panes.toggleSidebar} toggleInspector={panes.toggleInspector} focusApproval={focusApproval} />
      <ConnectionBanner retry={retry} />
      <Sidebar wide={showSidebar} selected={task?.id} select={selectTask} newTask={newTask} />
      {drawer && <button type="button" className="workspace-scrim" tabIndex={-1}
        onClick={dismissDrawer} aria-label={sidebarDrawer ? 'Close task drawer' : 'Close inspector drawer'} />}
      <Timeline task={task} api={api} newTask={newTask} approvalFocus={approvalFocus} inert={inspectorDrawer || sidebarDrawer}
        waitingForTask={selected !== undefined && task === undefined} />
      <ApprovalAnnouncements />
      <Inspector api={api} open={panes.showInspector} task={task} />
      <NewTaskSheet open={newTaskOpen} api={api} compareEnabled={demo} close={() => setNewTaskOpen(false)} created={(id) => {
        selectTask(id)
        setNewTaskOpen(false)
      }} />
    </div>
  )
}
