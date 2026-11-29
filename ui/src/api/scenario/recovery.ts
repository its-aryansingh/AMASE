import { requestTool } from './tools.ts'
import type { ScenarioApprovals } from './tools.ts'
import { demoRepoPath } from './two-agents.ts'
import type { ScenarioWorkspace } from './workspace.ts'

export async function seedRecovery(workspace: ScenarioWorkspace, approvals: ScenarioApprovals) {
  await workspace.emit('DaemonStarted', { version: '0.1.0-demo', pid: 1024, prev_shutdown: 'clean' })
  const repo = await workspace.register(demoRepoPath)
  const prompt = 'Check the integration test results'
  const task = await workspace.create({ repo, harness: 'acp', agent: 'gemini', prompt })
  const scope = await workspace.startTurn(task, prompt)
  const callId = 'integration-tests'
  const command = 'go test ../integration'
  const reason = 'The command runs outside the task worktree.'
  const permission = await requestTool(workspace, scope, {
    callId, tool: 'execute', input: { command }, requestAfterDecision: true,
  }, {
    verdict: 'escalate', latency: 26_100, reason,
    action: { schema_version: 1, runtime: 'acp', executable: 'go', operation: 'test.run',
      category: 'test', systems_touched: ['fs', 'process'], reversible: true, target: [] },
  })
  await approvals.request(workspace, {
    scope, ...permission,
    async resume(allowed) {
      await workspace.finishTurn(scope, { status: allowed ? 'ok' : 'error', stop_reason: 'permission_resolved' })
    },
  }, { callId, tool: 'execute', command, reason })

  await workspace.clock.advanceBy(1200)
  await workspace.emit('DaemonStarted', {
    version: '0.1.0-demo', pid: 1025, prev_shutdown: 'unclean',
    interrupted_turns: 1, expired_approvals: 1, possible_receipt_gap: true,
  })
  await workspace.emit('TurnInterrupted', { reason: 'daemon_crash' }, scope)
  await approvals.withdraw(workspace, scope, 'daemon_crash')
  await workspace.register(demoRepoPath)
}
