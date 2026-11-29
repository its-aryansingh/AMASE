import { ApiError } from '../client.ts'
import type { CreateTask, RewindRequest } from '../client.ts'
import type { AmaseEvent, Envelope, EventData, EventEnvelope, EventType, Harness, RewindPerformedData, TurnCompletedData } from '../types.ts'
import { initialState, project } from '../../state/projection.ts'
import type { ProjectedTask } from '../../state/model.ts'
import { ScenarioClock } from './clock.ts'
import { digest, ScenarioJournal } from './journal.ts'

export type Scope = Pick<Envelope, 'repo' | 'task' | 'session' | 'turn'>
export type TurnScope = Required<Scope>

interface Change {
  diff: string
  restored: string[]
  removed: string[]
}

export class ScenarioWorkspace {
  readonly clock = new ScenarioClock()
  readonly receipts = new ScenarioJournal()
  readonly journal = new ScenarioJournal()
  private events: AmaseEvent[] = []
  private state = initialState()
  private turnStarts = new Map<string, number>()
  private changes = new Map<string, Map<number, Change>>()
  private applied = new Map<string, Set<number>>()
  private listeners = new Set<(event: AmaseEvent) => void>()

  get snapshot() { return this.state }
  get history(): readonly AmaseEvent[] { return this.events }

  subscribe(listener: (event: AmaseEvent) => void) {
    this.listeners.add(listener)
    return () => { this.listeners.delete(listener) }
  }

  async emit<Type extends EventType>(type: Type, data: EventData[Type], scope: Scope = {}) {
    // The generic call keeps each payload coupled to its type.
    const envelope = { type, data, ...scope } as EventEnvelope
    const event = await this.journal.appendEvent(this.clock.now, envelope)
    this.events.push(event)
    this.state = project(this.state, event)
    this.listeners.forEach((listener) => listener(event))
    return event
  }

  makeId(prefix: string): string {
    return prefix + '_' + this.clock.now.toString(16).padStart(12, '0') + (this.state.lastSeq + 1).toString(16).padStart(10, '0')
  }

  async register(path: string) {
    const repo = (await digest(path)).slice(0, 12)
    await this.emit('RepoRegistered', { repo_id: repo, path }, { repo })
    return repo
  }

  async create(spec: CreateTask & Pick<EventData['TaskCreated'], 'group' | 'issue'>): Promise<string> {
    const repo = this.state.repos.has(spec.repo)
      ? spec.repo
      : [...this.state.repos].find(([, path]) => path === spec.repo)?.[0]
    if (!repo) throw new ApiError(404, 'repo_not_registered', 'The repository is not registered.')
    const task = this.makeId('tsk')
    const session = this.makeId('ses')
    const scope = { repo, task, session }
    const branch = 'amase/' + task
    await this.emit('TaskCreated', {
      task_id: task, repo_id: repo, harness: spec.harness, agent: spec.agent, base_ref: spec.base_ref ?? 'HEAD', prompt: spec.prompt,
      group: spec.group, issue: spec.issue,
    }, { repo, task })
    await this.emit('WorktreeCreated', { path: this.state.repos.get(repo) + '/.amase/worktrees/' + task, branch }, { repo, task })
    await this.emit('SessionStarted', {
      provider_id: spec.harness + '-' + session.slice(-10), model: spec.model,
    }, scope)
    return task
  }

  task(id: string): ProjectedTask {
    const task = this.state.tasks.get(id)
    if (!task) throw new ApiError(404, 'unknown_task', 'The task does not exist.')
    return task
  }

  async startTurn(taskId: string, prompt: string, pin?: EventData['PinInjected']): Promise<TurnScope> {
    const task = this.task(taskId)
    const running = task.turns.at(-1)
    if (running?.status === 'running') throw new ApiError(409, 'turn_in_progress', 'A turn is already in progress.')
    if (!task.session || task.sessionEnded || running?.stop_reason === 'daemon_crash') throw new ApiError(409, 'session_closed', 'The task session is closed.')
    const scope = { repo: task.repo_id, task: taskId, session: task.session, turn: (running?.n ?? 0) + 1 }
    if (pin) await this.emit('PinInjected', pin, scope)
    this.turnStarts.set(scope.task, this.clock.now)
    await this.emit('TurnStarted', { prompt }, scope)
    await this.checkpoint(scope, 'pre')
    return scope
  }

  async finishTurn(scope: TurnScope, result: TurnCompletedData) {
    if (this.task(scope.task).harness === 'claude' && result.status === 'ok') {
      await this.emit('TurnCompleted', { status: 'ok', stop_reason: 'stop_hook' }, scope)
    }
    await this.checkpoint(scope, 'post')
    await this.emit('TurnCompleted', {
      duration_ms: this.clock.now - (this.turnStarts.get(scope.task) ?? this.clock.now),
      ...result,
    }, scope)
    this.turnStarts.delete(scope.task)
  }

  isRunning(scope: TurnScope) {
    const turn = this.state.tasks.get(scope.task)?.turns.at(-1)
    return turn?.status === 'running' && turn.n === scope.turn && turn.session === scope.session
  }

  private checkpointRef(session: string, turn: number, phase: 'pre' | 'post') {
    return 'refs/amase/turns/' + session + '/' + turn + '/' + phase
  }

  private async checkpoint(scope: TurnScope, phase: 'pre' | 'post') {
    const ref = this.checkpointRef(scope.session, scope.turn, phase)
    await this.emit('CheckpointSaved', {
      phase, ref, commit: (await digest(ref)).slice(0, 40), tree: (await digest(ref + '/tree')).slice(0, 40),
    }, scope)
  }

  recordChange(scope: TurnScope, change: Change) {
    const taskChanges = this.changes.get(scope.task) ?? new Map<number, Change>()
    const applied = this.applied.get(scope.task) ?? new Set<number>()
    taskChanges.set(scope.turn, change)
    applied.add(scope.turn)
    this.changes.set(scope.task, taskChanges)
    this.applied.set(scope.task, applied)
  }

  diff(task: string, turn: number) {
    const saved = this.task(task).turns.find((candidate) => candidate.n === turn)
    if (!saved?.checkpoints?.post) throw new ApiError(404, 'diff_unavailable', 'This turn has no post-turn checkpoint.')
    return this.changes.get(task)?.get(turn)?.diff ?? ''
  }

  async rewind(id: string, body: RewindRequest): Promise<RewindPerformedData> {
    const task = this.task(id)
    if (task.turns.at(-1)?.status === 'running') {
      throw new ApiError(409, 'turn_in_progress', 'Interrupt the current turn before rewinding.')
    }
    const turn = task.turns.find((candidate) => candidate.n === body.to_turn)
    if (!turn?.checkpoints?.pre) throw new ApiError(404, 'checkpoint_not_found', 'This turn has no pre-turn checkpoint.')

    const restored = new Set<string>()
    const removed = new Set<string>()
    const applied = this.applied.get(id)
    const changes = this.changes.get(id)
    for (const n of applied ?? []) {
      if (n < turn.n) continue
      const change = changes?.get(n)
      change?.restored.forEach((path) => restored.add(path))
      change?.removed.forEach((path) => removed.add(path))
      applied?.delete(n)
    }
    for (const path of removed) restored.delete(path)

    const result = {
      to_ref: this.checkpointRef(turn.session, turn.n, body.phase),
      undo_ref: 'refs/amase/undo/' + id + '/' + (BigInt(this.clock.now) * 1_000_000n + BigInt(this.state.lastSeq + 1)),
      restored: restored.size > 0 ? [...restored].sort() : undefined,
      removed: removed.size > 0 ? [...removed].sort() : undefined,
    }
    await this.emit('RewindPerformed', result, { repo: task.repo_id, task: id, session: turn.session, turn: turn.n })
    return result
  }

  harness(scope: TurnScope): Harness {
    const harness = this.task(scope.task).harness
    if (harness === 'claude' || harness === 'codex' || harness === 'acp') return harness
    throw new Error('Unknown scenario harness ' + harness)
  }
}
