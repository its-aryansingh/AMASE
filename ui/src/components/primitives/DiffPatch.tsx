import { cn } from '../../lib/cn.ts'
import type { DiffHunk, DiffLine } from '../../lib/diff.ts'

const signs = { add: '+', del: '−', ctx: ' ', meta: '' }
const lineLabels = { add: 'Added: ', del: 'Removed: ', ctx: '', meta: '' }

export function DiffCounts({ additions, deletions }: { additions: number; deletions: number }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-2.5 font-mono">
      <span className={additions ? 'text-ok' : 'text-fg-2'} aria-label={additions + ' additions'}>+{additions}</span>
      <span className={deletions ? 'text-deny' : 'text-fg-2'} aria-label={deletions + ' deletions'}>−{deletions}</span>
    </span>
  )
}

function DiffRow({ line }: { line: DiffLine }) {
  return (
    <tr className={cn(line.kind === 'add' && 'bg-ok-bg', line.kind === 'del' && 'bg-deny-bg')}>
      <td className="w-0 min-w-9 border-r border-line/70 px-2 text-right text-fg-2 select-none">{line.oldNo}</td>
      <td className="w-0 min-w-9 border-r border-line/70 px-2 text-right text-fg-2 select-none">{line.newNo}</td>
      <td className={cn('whitespace-pre pr-3', line.kind === 'meta' && 'text-fg-2')}>
        <span className="sr-only">{lineLabels[line.kind]}</span>
        <span aria-hidden="true" className={cn('inline-block w-5 text-center select-none',
          line.kind === 'add' && 'text-ok', line.kind === 'del' && 'text-deny')}>{signs[line.kind]}</span>
        {line.text}
      </td>
    </tr>
  )
}

export function DiffHunksTable({ label, hunks, className }: { label: string; hunks: readonly DiffHunk[]; className?: string }) {
  return (
    <div tabIndex={0} role="region" aria-label={label}
      className={cn('max-w-full overflow-x-auto rounded-b-md outline-offset-[-2px]', className)}>
      <table className="w-max min-w-full border-collapse text-left font-mono leading-6">
        <thead className="sr-only"><tr><th>Old line</th><th>New line</th><th>Change</th></tr></thead>
        {hunks.map((hunk, index) => (
          <tbody key={index}>
            {hunk.header && (
              <tr className="border-y border-line bg-bg-2 text-fg-2 first:border-t-0">
                <td colSpan={3} className="px-3 py-0.5 whitespace-pre">{hunk.header}</td>
              </tr>
            )}
            {hunk.lines.map((line, row) => <DiffRow key={row} line={line} />)}
          </tbody>
        ))}
      </table>
    </div>
  )
}
