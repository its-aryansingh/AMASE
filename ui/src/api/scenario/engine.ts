import { ApiError } from '../client.ts'
import type { Api } from '../client.ts'
import type { Feed } from '../feed.ts'
import type { AmaseEvent, State, Task } from '../types.ts'
import { demoHarnesses, resolveDemoIssue, runDemoComparison } from './compare.ts'
import { seedCompare, startCompareStory } from './compare-story.ts'
import { seedEmpty } from './empty.ts'
import { seedRecovery } from './recovery.ts'
import { seedStress } from './stress.ts'
import { ScenarioApprovals } from './tools.ts'
import { seedTwoAgents } from './two-agents.ts'
import { ScenarioWorkspace } from './workspace.ts'
import type { TurnScope } from './workspace.ts'

const seeds = { 'two-agents': seedTwoAgents, recovery: seedRecovery, empty: seedEmpty, stress: seedStress, compare: seedCompare }
export type ScenarioName = keyof typeof seeds

export function createScenarioEngine(name: ScenarioName) {
  const workspace = new ScenarioWorkspace()
  const approvals = new ScenarioApprovals()
  const ready = seeds[name](workspace, approvals)
  let queue: Promise<unknown> = ready

  function run<T>(action: () => T | Promise<T>): Promise<T> {
    const next = queue.then(async () => {
      await ready
      return action()
    })
    queue = next.catch(() => undefined)
    return next
  }

  function finishLater(scope: TurnScope) {
    workspace.clock.after(850, async () => {
      if (!workspace.isRunning(scope)) return
      await workspace.emit('AssistantText', { text: 'The demo agent recorded this turn without changing the worktree.' }, scope)
      await workspace.finishTurn(scope, { status: 'ok', stop_reason: 'end_turn' })
    })
  }

  function getState(): State {
    const state = workspace.snapshot
    const tasks = new Map<string, Task>()
    for (const [id, { turns, sessionEnded: _sessionEnded, createdAt: _createdAt, ...task }] of state.tasks) {
      tasks.set(id, { ...task, turns: turns.map(({ signal: _signal, duration_ms: _duration, hookStatus: _hook, completionSeq: _completion, ...turn }) => turn) })
    }
    const approvals = [...state.approvals].map(([id, { resolutionReason: _resolutionReason, requestedAt: _requestedAt, ...approval }]) => [id, approval] as const)
    return {
      last_seq: state.lastSeq, daemon: state.daemon,
      repos: Object.fromEntries(state.repos), tasks: Object.fromEntries(tasks),
      approvals: Object.fromEntries(approvals), usage: state.usage,
    }
  }

  const api: Api = {
    harnesses: () => run(() => demoHarnesses.map((option) => ({ ...option }))),
    resolveIssue: (url) => run(() => resolveDemoIssue(url)),
    compare: (spec) => run(() => runDemoComparison(workspace, spec,
      name === 'compare' ? (scope) => startCompareStory(workspace, approvals, scope, false) : finishLater)),
    getState: (signal) => run(() => { signal?.throwIfAborted(); return getState() }),
    createTask: (spec) => run(async () => {
      const taskId = await workspace.create(spec)
      finishLater(await workspace.startTurn(taskId, spec.prompt))
      return { task_id: taskId }
    }),
    sendTurn: (task, { prompt }) => run(async () => {
      const scope = await workspace.startTurn(task, prompt)
      finishLater(scope)
      return { turn: scope.turn }
    }),
    interrupt: (taskId) => run(async () => {
      const task = workspace.task(taskId)
      const turn = task.turns.at(-1)
      if (turn?.status !== 'running') return
      const scope = { repo: task.repo_id, task: task.id, session: turn.session, turn: turn.n }
      await approvals.withdraw(workspace, scope, 'withdrawn')
      await workspace.finishTurn(scope, { status: 'interrupted', stop_reason: 'interrupted' })
    }),
    decide: (approval, body) => run(() => approvals.decide(workspace, approval, body)),
    diff: (task, turn, signal) => run(() => { signal?.throwIfAborted(); return workspace.diff(task, turn) }),
    rewind: (task, body) => run(() => workspace.rewind(task, body)),
    verify: (signal) => run(() => { signal?.throwIfAborted(); return workspace.receipts.verify() }),
  }

  const feed: Feed = {
    subscribe(publish, fromSeq = 0) {
      let active = true
      let unsubscribe: (() => void) | undefined
      let timer: ReturnType<typeof setInterval> | undefined
      const reportError = (error: unknown) => {
        if (!active) return
        clearInterval(timer)
        publish({ kind: 'connection', connection: { status: 'failed',
          message: error instanceof ApiError ? error.message : 'The demo event stream could not start.' } })
      }
      publish({ kind: 'connection', connection: { status: 'connecting' } })
      void run(() => {
        if (!active) return
        const target = workspace.snapshot.lastSeq
        const event = (record: AmaseEvent) => publish({ kind: 'event', event: record })
        publish({ kind: 'connection', connection: { status: 'replaying', target, received: Math.min(fromSeq, target) } })
        for (const record of workspace.history) {
          if (record.seq > fromSeq) event(record)
        }
        unsubscribe = workspace.subscribe(event)
        publish({ kind: 'connection', connection: { status: 'online' } })

        let tick = performance.now()
        timer = setInterval(() => {
          const now = performance.now()
          const delta = Math.floor(now - tick)
          tick += delta
          void run(() => { if (active) return workspace.clock.advanceBy(delta) }).catch(reportError)
        }, 250)
      }).catch(reportError)

      return () => {
        active = false
        unsubscribe?.()
        clearInterval(timer)
      }
    },
  }

  return {
    api, feed,
    getEvents: () => run(() => [...workspace.history]),
    virtualTime: () => workspace.clock.now,
    advanceBy: (ms: number) => run(() => {
      if (!Number.isSafeInteger(ms) || ms < 0) throw new RangeError('Advance requires nonnegative integer milliseconds.')
      return workspace.clock.advanceBy(ms)
    }),
  }
}
