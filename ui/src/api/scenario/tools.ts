import { ApiError } from '../client.ts'
import type { ApprovalDecision } from '../client.ts'
import type { Action, JsonValue, PolicyDecidedData } from '../types.ts'
import { digest, encodeGoJSON, isoTime } from './journal.ts'
import type { ScenarioWorkspace, TurnScope } from './workspace.ts'

interface Tool {
  callId: string
  tool: string
  input: JsonValue
  requestAfterDecision?: boolean
}

interface Permission {
  verdict: 'allow' | 'deny' | 'escalate'
  action: Action
  latency: number
  reason?: string
  rules?: string[]
}

interface ReceiptContext {
  source: string
  action: Action
  fingerprint: string
  rules?: string[]
  reason?: string
}

async function recordReceipt(workspace: ScenarioWorkspace, scope: TurnScope, callId: string, context: ReceiptContext, decision: 'allow' | 'deny', by: string) {
  const { fingerprint, action, source, rules, reason } = context
  await workspace.receipts.append(isoTime(workspace.clock.now), 'receipt', {
    fingerprint, verdict: decision, decided_by: by, rules, reason,
    session: scope.session, call_id: callId, source, analyzer_version: 'toolgate-audit/0.1.0', action,
  })
}

export function requestTool(workspace: ScenarioWorkspace, scope: TurnScope, tool: Tool, permission: Permission): Promise<ReceiptContext>
export function requestTool(workspace: ScenarioWorkspace, scope: TurnScope, tool: Tool): Promise<undefined>
export async function requestTool(workspace: ScenarioWorkspace, scope: TurnScope, tool: Tool, permission?: Permission): Promise<ReceiptContext | undefined> {
  const harness = workspace.harness(scope)
  const source = harness === 'claude' ? 'pretooluse_hook' : harness === 'codex' ? 'codex_rpc' : 'acp_permission'
  const context = permission && {
    source, action: permission.action, fingerprint: await digest(encodeGoJSON(permission.action)),
    rules: permission.rules, reason: permission.reason,
  }
  const decision: PolicyDecidedData | undefined = permission && {
    call_id: tool.callId, verdict: permission.verdict, source, fingerprint: context?.fingerprint,
    reason: permission.reason, rules: permission.rules, decided_in_ns: permission.latency,
  }
  const publishRequest = () => workspace.emit('ToolRequested', {
    call_id: tool.callId, tool: tool.tool, input: tool.input,
    action: harness === 'claude' ? context?.action : undefined,
    fingerprint: harness === 'claude' ? context?.fingerprint : undefined,
  }, scope)
  if (!tool.requestAfterDecision) await publishRequest()
  if (decision) await workspace.emit('PolicyDecided', decision, scope)
  if (tool.requestAfterDecision) await publishRequest()
  if (decision && permission?.verdict === 'escalate' && harness === 'claude') {
    await workspace.emit('PolicyDecided', { ...decision, source: 'can_use_tool' }, scope)
  }
  if (!context || !permission) return undefined
  if (permission.verdict === 'allow' || permission.verdict === 'deny') {
    await recordReceipt(workspace, scope, tool.callId, context, permission.verdict, 'policy')
  }
  return { ...context, source: harness === 'claude' ? 'can_use_tool' : source }
}

export async function completeTool(
  workspace: ScenarioWorkspace, scope: TurnScope, callId: string, output: string, status?: number | { isError: boolean },
) {
  const exitCode = typeof status === 'number' ? status : undefined
  await workspace.emit('ToolCompleted', {
    call_id: callId,
    is_error: typeof status === 'object' ? status.isError : (exitCode ?? 0) !== 0,
    exit_code: exitCode,
    output_bytes: new TextEncoder().encode(output).length,
    output_sha256: await digest(output),
    output_prefix: output,
  }, scope)
}

interface Waiting extends ReceiptContext {
  scope: TurnScope
  resume: (allowed: boolean) => Promise<void>
}

export class ScenarioApprovals {
  private waiting = new Map<string, Waiting>()

  async request(workspace: ScenarioWorkspace, wait: Waiting, details: {
    callId: string; tool: string; command?: string; reason?: string; rules?: string[]
  }) {
    const approval = workspace.makeId('apr')
    const timeout = 120_000
    await workspace.emit('ApprovalRequested', {
      approval_id: approval, call_id: details.callId, tool: details.tool, command: details.command, reason: details.reason,
      rules: details.rules, deadline: isoTime(workspace.clock.now + timeout),
    }, wait.scope)
    this.waiting.set(approval, wait)
    workspace.clock.after(timeout, async () => {
      if (this.waiting.has(approval)) await this.decide(workspace, approval, { decision: 'deny' }, 'timeout')
    })
    return approval
  }

  async decide(workspace: ScenarioWorkspace, id: string, body: ApprovalDecision, by: 'human' | 'timeout' = 'human') {
    const approval = workspace.snapshot.approvals.get(id)
    if (!approval) throw new ApiError(404, 'unknown_approval', 'The approval does not exist.')
    const wait = this.waiting.get(id)
    if (!wait || approval.state !== 'pending') throw new ApiError(409, 'already_resolved', 'The approval has already been resolved.')
    await workspace.emit('ApprovalResolved', {
      approval_id: id, call_id: approval.call_id, decision: body.decision, by, reason: body.reason,
    }, wait.scope)
    this.waiting.delete(id)
    await recordReceipt(workspace, wait.scope, approval.call_id, { ...wait, reason: body.reason ?? wait.reason }, body.decision, by)
    await wait.resume(body.decision === 'allow')
  }

  async withdraw(workspace: ScenarioWorkspace, scope: TurnScope, reason: string) {
    for (const [id, wait] of this.waiting) {
      if (wait.scope.task !== scope.task || wait.scope.turn !== scope.turn) continue
      const approval = workspace.snapshot.approvals.get(id)
      if (!approval) continue
      const eventScope = reason === 'daemon_crash' ? { ...scope, repo: undefined } : scope
      await workspace.emit('ApprovalExpired', { approval_id: id, call_id: approval.call_id, reason }, eventScope)
      this.waiting.delete(id)
    }
  }
}
