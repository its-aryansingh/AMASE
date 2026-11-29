import { useEffect, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { registerKey } from '../../lib/keys.ts'
import type { ProjectedTask } from '../../state/model.ts'
import { useStore } from '../../state/store.ts'
import { Spinner } from '../primitives/Spinner.tsx'
import { Tabs } from '../primitives/Tabs.tsx'
import { DiffView } from './DiffView.tsx'
import { RewindDialog } from './RewindDialog.tsx'
import type { RewindTarget } from './RewindDialog.tsx'
import { TaskDetails } from './TaskDetails.tsx'

type InspectorTab = 'diff' | 'details'

function InspectorEmpty() {
  const connection = useStore((state) => state.connection.status)
  return (
    <div className="p-4 text-fg-2">
      {connection === 'connecting' || connection === 'replaying'
        ? <Spinner label="Loading task…" />
        : <p>Select a task to inspect its changes and details.</p>}
    </div>
  )
}

export function Inspector({ api, task, open }: { api: Api; task?: ProjectedTask; open: boolean }) {
  const [tab, setTab] = useState<InspectorTab>('diff')
  const [selection, setSelection] = useState<{ taskId: string; turn: number }>()
  const [rewind, setRewind] = useState<RewindTarget>()

  const turns = task?.turns ?? []
  const turn = (selection?.taskId === task?.id ? turns.find((turn) => turn.n === selection?.turn) : undefined)
    ?? turns.findLast((turn) => turn.checkpoints?.post) ?? turns.at(-1)
  const taskId = task?.id
  const selectedTurn = turn?.n
  const pre = turn?.checkpoints?.pre
  const running = turns.at(-1)?.status === 'running'
  const target = open && rewind?.taskId === taskId ? rewind : undefined

  function openRewind() {
    if (!running && taskId !== undefined && selectedTurn !== undefined && pre) setRewind({ taskId, turn: selectedTurn, pre })
  }

  useEffect(() => {
    if (!open || target || running || taskId === undefined || selectedTurn === undefined || !pre) return
    const checkpoint = { taskId, turn: selectedTurn, pre }
    return registerKey('r', () => setRewind(checkpoint))
  }, [open, target, running, taskId, selectedTurn, pre])

  // The drawer needs the shell as its containing block when the inspector track collapses.
  return (
    <aside className="workspace-inspector flex min-h-0 flex-col overflow-hidden [@media(max-width:1439px)]:[grid-area:auto]" id="workspace-inspector"
      aria-labelledby="inspector-heading" hidden={!open} tabIndex={-1}>
      <div className="pane-heading shrink-0">
        <h2 id="inspector-heading" className="font-semibold">Inspector</h2>
      </div>
      {task ? (
        <Tabs<InspectorTab> label="Inspector views" value={tab} onChange={setTab}
          className="flex min-h-0 flex-1 flex-col [&>.am-tablist]:shrink-0 [&>.am-tablist]:px-4 [&>.am-tabpanel:not([hidden])]:flex [&>.am-tabpanel]:min-h-0 [&>.am-tabpanel]:flex-1 [&>.am-tabpanel]:flex-col [&>.am-tabpanel]:p-0 [&>.am-tabpanel]:outline-offset-[-2px]"
          items={[
            {
              value: 'diff', label: 'Diff',
              content: open && tab === 'diff' && (
                <DiffView key={task.id} api={api} taskId={task.id} turns={turns} turn={turn} running={running}
                  onTurnChange={(turn) => setSelection({ taskId: task.id, turn })} onRewind={openRewind} />
              ),
            },
            {
              value: 'details', label: 'Details',
              content: open && tab === 'details' && <TaskDetails key={task.id} task={task} />,
            },
          ]} />
      ) : open && <InspectorEmpty />}
      <RewindDialog api={api} target={target} onClose={() => setRewind(undefined)} />
    </aside>
  )
}
