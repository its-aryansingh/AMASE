import type { ProjectedTask } from '../../state/model.ts'

type TaskEntry =
  | { kind: 'task'; task: ProjectedTask }
  | { kind: 'group'; id: string; tasks: ProjectedTask[] }

export function sidebarGroups(tasks: Iterable<ProjectedTask>) {
  const repos = new Map<string, TaskEntry[]>()
  const comparisons = new Map<string, Extract<TaskEntry, { kind: 'group' }>>()
  for (const task of tasks) {
    let entries = repos.get(task.repo_id)
    if (!entries) { entries = []; repos.set(task.repo_id, entries) }
    if (!task.group) {
      entries.push({ kind: 'task', task })
      continue
    }
    const key = JSON.stringify([task.repo_id, task.group])
    const comparison = comparisons.get(key)
    if (comparison) comparison.tasks.push(task)
    else {
      const entry: Extract<TaskEntry, { kind: 'group' }> = { kind: 'group', id: task.group, tasks: [task] }
      entries.push(entry)
      comparisons.set(key, entry)
    }
  }
  return repos
}

export function sidebarTasks(groups: ReturnType<typeof sidebarGroups>) {
  return [...groups.values()].flatMap((entries) => entries.flatMap((entry) => entry.kind === 'group' ? entry.tasks : [entry.task]))
}

export function groupTitle(task: ProjectedTask) {
  return task.issue ? `#${task.issue.number} ${task.issue.title}` : task.prompt.trim().split(/\r?\n/, 1)[0] || 'Agent comparison'
}
