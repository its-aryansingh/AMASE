import assert from 'node:assert/strict'
import { test } from 'node:test'
import { emptyUsage } from '../../state/model.ts'
import type { ProjectedTask } from '../../state/model.ts'
import { groupTitle, sidebarGroups, sidebarTasks } from './taskGroups.ts'

const task = (id: string, repo_id: string, group?: string): ProjectedTask => ({
  id, repo_id, group, harness: 'claude', base_ref: 'HEAD', prompt: 'Fix Sum\nmore details', turns: [], usage: emptyUsage(), signals: 0,
})

test('sidebar keyboard order follows the first appearance of a repository and group', () => {
  const rows = [task('g1', 'one', 'group'), task('u1', 'two'), task('u2', 'one'), task('g2', 'one', 'group'), task('u3', 'two')]
  assert.deepEqual(sidebarTasks(sidebarGroups(rows)).map(({ id }) => id), ['g1', 'g2', 'u2', 'u1', 'u3'])
  assert.equal(groupTitle(rows[0]!), 'Fix Sum')
})
