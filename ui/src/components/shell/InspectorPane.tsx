import type { ProjectedTask } from '../../state/model.ts'
import { Icon } from '../primitives/Icon.tsx'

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
