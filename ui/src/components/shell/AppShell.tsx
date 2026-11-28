import { useState } from 'react'
import type { Api } from '../../api/client.ts'
import { useStore } from '../../state/store.ts'
import { InspectorPane, Sidebar, TimelinePane } from './Panes.tsx'
import { TopStrip } from './TopStrip.tsx'
import { usePanes } from './usePanes.ts'

export function AppShell({ demo, api }: { demo: boolean; api: Api }) {
  const panes = usePanes()
  const [selected, select] = useState<string>()
  const task = useStore((state) => (selected ? state.tasks.get(selected) : undefined) ?? state.tasks.values().next().value)

  function selectTask(id: string) {
    select(id)
    if (panes.narrow && panes.showSidebar) {
      panes.toggleSidebar()
      document.getElementById('workspace-main')?.focus({ preventScroll: true })
    }
  }

  return (
    <div className="workspace-shell"
      data-sidebar={panes.showSidebar ? 'wide' : 'rail'} data-inspector={panes.showInspector ? 'open' : 'closed'}>
      <a href="#workspace-main" className="sr-only z-10 focus:not-sr-only focus:absolute focus:top-1 focus:left-1 focus:rounded-md focus:bg-bg-1 focus:px-3 focus:py-1">
        Skip to timeline
      </a>
      <TopStrip api={api} demo={demo} sidebar={panes.showSidebar} inspector={panes.showInspector}
        toggleSidebar={panes.toggleSidebar} toggleInspector={panes.toggleInspector} />
      <Sidebar wide={panes.showSidebar} selected={task?.id} select={selectTask} />
      <TimelinePane task={task} />
      <InspectorPane open={panes.showInspector} task={task} />
    </div>
  )
}
