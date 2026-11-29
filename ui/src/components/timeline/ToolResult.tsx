import { useId, useState } from 'react'
import type { AttritionDetectedData, ToolCompletedData } from '../../api/types.ts'
import { cn } from '../../lib/cn.ts'
import { Chip } from '../primitives/Chip.tsx'
import { count } from '../shell/format.ts'

const previewLines = 12

export function ToolResult({ result, attrition }: { result?: ToolCompletedData; attrition: readonly AttritionDetectedData[] }) {
  const [expanded, setExpanded] = useState(false)
  const id = useId()
  if (!result && attrition.length === 0) return null

  const lines = result?.output_prefix ? result.output_prefix.split(/\r?\n/) : []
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
      {lines.length > 0 && <pre id={id} className={cn('tool-output', error && 'text-deny')}>{(expanded ? lines : lines.slice(0, previewLines)).join('\n')}</pre>}
      {lines.length > previewLines && <button type="button" className="w-fit rounded-sm text-info"
        onClick={() => setExpanded(!expanded)} aria-controls={id} aria-expanded={expanded}>
        {expanded ? 'Show fewer lines' : 'Show all ' + count(lines.length) + ' lines'}
      </button>}
    </div>
  )
}
