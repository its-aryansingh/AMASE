import type { Api } from '../../api/client.ts'
import type { CompareTaskResult } from '../../api/types.ts'
import { bestValue, compareMetrics } from '../../state/compareMetrics.ts'
import type { ProjectedApproval } from '../../state/model.ts'
import { useNow } from '../../state/now.tsx'
import { useStore } from '../../state/store.ts'
import { IssueLink } from '../sidebar/IssueField.tsx'
import { relativeAge, repoName } from '../shell/format.ts'
import { CompareColumn } from './CompareColumn.tsx'
import { agentLabel } from './agentLabel.ts'

export function CompareView({ api, group, expected, waiting, inert, openTask, reviewApproval }: {
  api: Api
  group: string
  expected?: readonly CompareTaskResult[]
  waiting: boolean
  inert: boolean
  openTask: (id: string) => void
  reviewApproval: (approval: ProjectedApproval) => void
}) {
  const state = useStore((value) => value)
  const now = useNow()
  const tasks = [...state.tasks.values()].filter((task) => task.group === group)
  const first = tasks[0]
  const repo = first && (state.repos.get(first.repo_id) ?? first.repo_id)
  const entries = new Map<string, { label: string }>()
  for (const result of expected ?? []) {
    if (result.task_id) entries.set(result.task_id, { label: agentLabel(result.harness, result.agent) })
  }
  for (const task of tasks) entries.set(task.id, { label: agentLabel(task.harness, task.agent) })
  const metrics = new Map(tasks.map((task) => [task.id, compareMetrics(task, state, now)]))
  const markers = bestValue(metrics)
  const loading = waiting || state.connection.status === 'connecting' || state.connection.status === 'replaying'
  const allErrors = entries.size > 0 && [...entries.keys()].every((id) => metrics.get(id)?.status === 'Error')

  return <main className="workspace-main compare-main" id="workspace-main" tabIndex={-1} inert={inert}>
    <header className="compare-heading">
      <h1>Compare agents</h1>
      {first?.issue ? <IssueLink issue={first.issue} /> : first && <p className="truncate" title={first.prompt}>{first.prompt}</p>}
      <div className="compare-meta">
        {repo && <span className="truncate" title={repo}>{repoName(repo)}</span>}
        {first?.createdAt && <time dateTime={first.createdAt}>{relativeAge(now, first.createdAt)}</time>}
        <span>{entries.size} {entries.size === 1 ? 'agent' : 'agents'}</span>
      </div>
    </header>
    {allErrors && <p className="workspace-error compare-notice" role="status">All agents ended with an error. Open a timeline to see what happened.</p>}
    {!entries.size && <p className="compare-notice" role="status">{loading ? 'Loading comparison…' : 'No tasks are available for this comparison.'}</p>}
    <ul className="compare-grid" aria-label="Agent results" tabIndex={0}>
      {[...entries].map(([id, { label }]) => {
        const task = state.tasks.get(id)
        const data = metrics.get(id)
        if (task && data && !task.removed) return <CompareColumn key={id} task={task} metrics={data}
          api={api} markers={markers.get(id) ?? []} openTask={openTask} reviewApproval={reviewApproval} />
        return <li key={id} className="compare-card" aria-busy={!task && loading}>
          <h2 className="text-base font-semibold">{label}</h2>
          {!task && loading ? <div aria-label="Loading task" className="grid gap-3 py-3">
            <div className="task-skeleton h-16 rounded-md bg-bg-2" /><div className="task-skeleton h-24 rounded-md bg-bg-2" />
          </div> : <p className="py-3 text-fg-2">This task is no longer in the workspace</p>}
        </li>
      })}
    </ul>
  </main>
}
