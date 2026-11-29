import { useId, useState } from 'react'
import type { AttritionDetectedData, ToolCompletedData } from '../../api/types.ts'
import { cn } from '../../lib/cn.ts'
import { isClaudeEditTool, parseClaudeEditResult, relativeToWorktree } from '../../lib/toolEdit.ts'
import { Chip } from '../primitives/Chip.tsx'
import { DiffCounts, DiffHunksTable } from '../primitives/DiffPatch.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { count } from '../shell/format.ts'

const previewLines = 12

export function ToolResult({ result, attrition, toolName, worktree, fallbackPath }: {
  result?: ToolCompletedData
  attrition: readonly AttritionDetectedData[]
  toolName?: string
  worktree?: string
  fallbackPath?: string
}) {
  const [expanded, setExpanded] = useState(false)
  const [patchOpen, setPatchOpen] = useState(false)
  const id = useId()
  const patchId = useId()
  if (!result && attrition.length === 0) return null

  const edit = isClaudeEditTool(toolName) ? parseClaudeEditResult(result?.output_prefix, worktree) : undefined
  const editPath = edit ? (edit.filePath ?? (fallbackPath ? relativeToWorktree(fallbackPath, worktree) : undefined)) : undefined
  const rawEditPath = edit?.rawPath ?? fallbackPath
  const lines = !edit && result?.output_prefix ? result.output_prefix.split(/\r?\n/) : []
  const error = !!result?.is_error
  const exit = result?.exit_code
  const hash = result?.output_sha256

  return (
    <div className="tool-result">
      <div className="flex flex-wrap items-center gap-2">
        {exit !== undefined && <Chip tone={exit === 0 ? 'ok' : 'deny'} className="font-mono">exit {exit}</Chip>}
        {error && (exit === undefined || exit === 0) && <Chip tone="deny">Tool error</Chip>}
        {result && <div className="flex flex-wrap gap-x-1.5 font-mono text-fg-2">
          <span>{count(result.output_bytes)} bytes</span>{hash && <span title={hash}>· sha {hash.slice(0, 8)}</span>}
        </div>}
        {[...new Set(attrition.map(({ kind }) => kind))].map((kind) => (
          <Chip tone="warn" key={kind} className="wrap-anywhere">Output truncated ({kind})</Chip>
        ))}
      </div>
      {edit ? (
        <div className="tool-edit">
          <div className="tool-edit-header">
            <Icon name="file" className="text-fg-2" />
            <code className="min-w-0 flex-1 wrap-anywhere" title={rawEditPath}>{editPath ?? 'Edited file'}</code>
            {edit.hunks.length > 0 && <DiffCounts additions={edit.additions} deletions={edit.deletions} />}
          </div>
          {edit.hunks.length > 0 && (
            <>
              <button type="button" className="tool-edit-toggle"
                onClick={() => setPatchOpen(!patchOpen)} aria-controls={patchId} aria-expanded={patchOpen}>
                <Icon name="chevron" className={cn('prompt-chevron text-fg-2', patchOpen && 'rotate-90')} />
                <span>{patchOpen ? 'Hide change' : 'Show change'}</span>
              </button>
              {patchOpen && (
                <div id={patchId} className="tool-edit-patch">
                  <DiffHunksTable label={'Change for ' + (editPath ?? 'file')} hunks={edit.hunks} className="max-h-96 overflow-auto" />
                </div>
              )}
            </>
          )}
        </div>
      ) : (
        <>
          {lines.length > 0 && <pre id={id} className={cn('tool-output', error && 'text-deny')}>{(expanded ? lines : lines.slice(0, previewLines)).join('\n')}</pre>}
          {lines.length > previewLines && <button type="button" className="w-fit rounded-sm text-info"
            onClick={() => setExpanded(!expanded)} aria-controls={id} aria-expanded={expanded}>
            {expanded ? 'Show fewer lines' : 'Show all ' + count(lines.length) + ' lines'}
          </button>}
        </>
      )}
    </div>
  )
}
