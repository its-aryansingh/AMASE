import { memo } from 'react'
import type { Api } from '../../api/client.ts'
import type { JsonValue, ObservedAction } from '../../api/types.ts'
import { cn } from '../../lib/cn.ts'
import type { ProjectedApproval, ToolCall } from '../../state/model.ts'
import { useStore } from '../../state/store.ts'
import { Chip } from '../primitives/Chip.tsx'
import type { ChipTone } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'
import type { IconName } from '../primitives/Icon.tsx'
import { ApprovalCard } from './ApprovalCard.tsx'
import { approvalOutcome } from './approvalStatus.ts'
import { PolicyEvidence } from './PolicyEvidence.tsx'
import { ToolResult } from './ToolResult.tsx'

const categories = new Map<string, IconName>([
  ['read', 'file'], ['write', 'diff'], ['edit', 'diff'], ['delete', 'x'], ['network', 'signal'], ['test', 'play'], ['vcs', 'git-branch'],
])
const tones: Readonly<Record<string, ChipTone>> = { allow: 'ok', deny: 'deny', escalate: 'warn' }
const protocolTitles = new Map([
  ['commandExecution', 'Shell'], ['fileChange', 'Edit'], ['webSearch', 'Search'],
  ['mcpToolCall', 'MCP tool'], ['dynamicToolCall', 'Tool call'], ['execute', 'Shell'],
])
const actionTitles = new Map([
  ['fs.read', 'Read'], ['fs.write', 'Edit'], ['fs.delete', 'Delete'],
  ['net.fetch', 'Fetch'], ['proc.exec', 'Shell'],
])
const categoryTitles = new Map([
  ['read', 'Read'], ['write', 'Edit'], ['edit', 'Edit'], ['delete', 'Delete'],
  ['network', 'Fetch'], ['test', 'Test'], ['vcs', 'Git'], ['exec', 'Shell'],
])

function displayTitle(raw: string, action?: ObservedAction) {
  const fallback = protocolTitles.get(raw)
  if (!fallback) return raw
  return (action && (actionTitles.get(action.operation) ?? categoryTitles.get(action.category))) ?? fallback
}

function objectValue(input: JsonValue | undefined, key: string) {
  return input && typeof input === 'object' && !Array.isArray(input) ? input[key] : undefined
}

function toolTarget(tool: ToolCall, approval?: ProjectedApproval) {
  const input = tool.request?.input
  if (typeof input === 'string') return input
  if (approval?.command) return approval.command
  for (const key of ['command', 'cmd', 'file_path', 'path', 'filePath', 'url', 'pattern']) {
    const value = objectValue(input, key)
    if (typeof value === 'string' && value) return value
    if (key === 'command' && Array.isArray(value) && value.every((part) => typeof part === 'string')) return value.join(' ')
  }
  const action = tool.request?.action
  return action && 'operation' in action ? action.target?.join(', ') : undefined
}

function Card({ tool, api }: { tool: ToolCall; api: Api }) {
  const approval = useStore((state) => {
    const ids = tool.approvalIds
    const pending = ids.find((id) => state.approvals.get(id)?.state === 'pending')
    const effective = pending ?? ids.at(-1)
    return effective === undefined ? undefined : state.approvals.get(effective)
  })
  const last = tool.decisions.at(-1)
  const outcome = approval && approvalOutcome(approval)
  const verdict = outcome?.verdict ?? last?.verdict
  const target = toolTarget(tool, approval)
  const action = tool.request?.action
  const cava = action && 'operation' in action ? action : undefined
  const glyph = cava?.category ? categories.get(cava.category) ?? 'terminal' : 'terminal'
  const raw = tool.request?.tool || approval?.tool || 'Tool call'
  const name = displayTitle(raw, cava)

  return (
    <article className="tool-card" aria-label={name + (target ? ', ' + target : '')} data-tool-key={tool.key}>
      <header className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1.5">
        <Icon name={glyph} size={20} className="text-fg-2" />
        <h3 className="min-w-0 font-semibold wrap-anywhere">{name}</h3>
        {name !== raw && <code className="text-xs wrap-anywhere text-fg-3">{raw}</code>}
        {cava && <span className="flex flex-wrap gap-x-2 text-xs text-fg-2">
          <span className="wrap-anywhere">{cava.category}</span>
          {cava.reversible !== undefined && <span>{cava.reversible ? 'reversible' : 'irreversible'}</span>}
        </span>}
        <div className="ml-auto flex flex-wrap justify-end gap-1.5">
          {verdict && <Chip tone={tones[verdict]}>
            {approval?.state === 'pending' ? 'Needs approval' : verdict}{outcome?.actor && ' · ' + outcome.actor}
          </Chip>}
          {tool.decisions.length === 0 && <Chip>ungated</Chip>}
        </div>
      </header>
      {target && <details className="tool-command">
        <summary aria-label="Toggle full command or path" className="flex min-w-0 list-none items-start gap-1.5" title={target}>
          <Icon name="chevron" className={cn('prompt-chevron mt-0.5 text-fg-2')} />
          <code className="tool-command-label min-w-0">{target}</code>
        </summary>
      </details>}
      <PolicyEvidence decisions={tool.decisions} />
      {last?.reason && last.reason !== approval?.reason && <p className="text-xs whitespace-pre-wrap wrap-anywhere text-fg-2">{last.reason}</p>}
      <ToolResult result={tool.result} attrition={tool.attrition} />
      {tool.approvalIds.map((id) => <ApprovalCard key={id} id={id} api={api} />)}
    </article>
  )
}

export const ToolCard = memo(function ToolCard({ id, api }: { id: string; api: Api }) {
  const tool = useStore((state) => state.tools.get(id))
  return tool ? <Card tool={tool} api={api} /> : null
})
