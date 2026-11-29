import { completeTool, requestTool } from './tools.ts'
import type { ScenarioWorkspace, TurnScope } from './workspace.ts'

const tasks = [
  { harness: 'claude', prompt: 'Check arithmetic edge cases', tool: 'Read' },
  { harness: 'codex', prompt: 'Review parser fixtures', tool: 'commandExecution' },
  { harness: 'claude', prompt: 'Trace configuration loading', tool: 'Read' },
  { harness: 'codex', prompt: 'Audit CLI test coverage', tool: 'commandExecution' },
] as const

async function inspectFixture(workspace: ScenarioWorkspace, scope: TurnScope, tool: string, fixture: number) {
  const callId = 'batch-' + scope.turn + '-fixture-' + fixture
  const path = 'testdata/fixture-' + fixture + '.json'
  await workspace.emit('AssistantText', { text: 'Checking ' + path + ' against the expected result.' }, scope)
  await requestTool(workspace, scope, {
    callId, tool, input: tool === 'Read' ? { file_path: path } : { command: 'cat ' + path },
  }, {
    verdict: 'allow', latency: 12_000 + fixture * 470,
    action: {
      schema_version: 1, runtime: workspace.harness(scope), operation: 'fs.read', category: 'read',
      systems_touched: ['fs'], reversible: true, target: [path],
    },
  })
  await completeTool(workspace, scope, callId, 'Fixture matches the expected result.', 0)
}

export async function seedStress(workspace: ScenarioWorkspace) {
  await workspace.emit('DaemonStarted', { version: '0.1.0-demo', pid: 1024, prev_shutdown: 'clean' })
  const app = await workspace.register('/workspace/amase-demo')
  const cli = await workspace.register('/workspace/amase-cli')
  await workspace.emit('QueueDropped', { queue: 'low', count: 3 })

  for (const [index, { harness, prompt, tool }] of tasks.entries()) {
    const task = await workspace.create({ repo: index < 2 ? app : cli, harness, prompt })
    for (let batch = 1; batch <= 8; batch++) {
      // Four workspace records, three per task, and 62 per turn across 32 turns.
      const turnEnd = workspace.snapshot.lastSeq + 62
      const scope = await workspace.startTurn(task, 'Review fixture batch ' + batch)
      for (let fixture = 1; fixture <= 12; fixture++) await inspectFixture(workspace, scope, tool, fixture)
      await workspace.emit('UsageReported', {
        message_id: 'batch-' + batch, input: 2_100, output: 380, cache_read: 640, cache_write: 40,
      }, scope)

      const completionRecords = harness === 'claude' ? 3 : 2
      for (let fixture = 1; workspace.snapshot.lastSeq < turnEnd - completionRecords; fixture++) {
        await workspace.emit('AssistantText', { text: 'The assertion for fixture ' + fixture + ' passed.' }, scope)
      }
      await workspace.clock.advanceBy(1_240)
      await workspace.finishTurn(scope, { status: 'ok', stop_reason: 'end_turn', cost_usd: 0.002 })
    }
  }
}
