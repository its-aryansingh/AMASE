import { demoRepoPath } from './two-agents.ts'
import type { ScenarioWorkspace } from './workspace.ts'

export async function seedEmpty(workspace: ScenarioWorkspace) {
  await workspace.emit('DaemonStarted', { version: '0.1.0-demo', pid: 1024, prev_shutdown: 'clean' })
  await workspace.register(demoRepoPath)
}
