import { useEffect, useRef, useState } from 'react'
import { cn } from '../../lib/cn.ts'
import type { DiffFile, DiffLine } from '../../lib/diff.ts'
import { Button } from '../primitives/Button.tsx'
import { Chip } from '../primitives/Chip.tsx'
import { Icon } from '../primitives/Icon.tsx'

const lineLimit = 400
const signs = { add: '+', del: '−', ctx: ' ', meta: '' }
const lineLabels = { add: 'Added: ', del: 'Removed: ', ctx: '', meta: '' }

function FileCounts({ file }: { file: DiffFile }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-2.5 font-mono">
      <span className={file.additions ? 'text-ok' : 'text-fg-2'} aria-label={file.additions + ' additions'}>+{file.additions}</span>
      <span className={file.deletions ? 'text-deny' : 'text-fg-2'} aria-label={file.deletions + ' deletions'}>−{file.deletions}</span>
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

function FilePatch({ file, path }: { file: DiffFile; path: string }) {
  const [expanded, setExpanded] = useState(false)
  if (!file.hunks.length) {
    return (
      <p className="px-3 py-2.5 text-xs text-fg-2">
        {file.status === 'binary' ? 'Binary file changed.' : 'No line changes.'}
      </p>
    )
  }

  const lines = file.hunks.reduce((count, hunk) => count + hunk.lines.length, 0)
  const large = lines > lineLimit

  return (
    <>
      {large && (
        <div className="p-2">
          <Button variant="ghost" size="sm" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
            {expanded ? 'Hide' : 'Show'} {lines.toLocaleString()} lines
          </Button>
        </div>
      )}
      {(!large || expanded) && (
        <div tabIndex={0} role="region" aria-label={'Diff for ' + path}
          className="max-w-full overflow-x-auto rounded-b-md outline-offset-[-2px]">
          <table className="w-max min-w-full border-collapse text-left font-mono leading-6">
            <thead className="sr-only"><tr><th>Old line</th><th>New line</th><th>Change</th></tr></thead>
            {file.hunks.map((hunk, index) => (
              <tbody key={index}>
                <tr className="border-y border-line bg-bg-2 text-fg-2 first:border-t-0">
                  <td colSpan={3} className="px-3 py-0.5 whitespace-pre">{hunk.header}</td>
                </tr>
                {hunk.lines.map((line, row) => <DiffRow key={row} line={line} />)}
              </tbody>
            ))}
          </table>
        </div>
      )}
    </>
  )
}

export function DiffFiles({ files }: { files: DiffFile[] }) {
  const headings = useRef(new Map<number, HTMLHeadingElement>())
  const scrollContainer = useRef<HTMLDivElement>(null)
  useEffect(() => { scrollContainer.current?.scrollTo(0, 0) }, [files])

  function goToFile(index: number) {
    const heading = headings.current.get(index)
    heading?.focus({ preventScroll: true })
    heading?.scrollIntoView({ block: 'start', inline: 'nearest' })
  }

  return (
    <div ref={scrollContainer} className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-4 pb-4">
      <h3 className="mb-2 flex items-center justify-between gap-2 font-medium">
        Changed files <span className="text-xs text-fg-2">{files.length.toLocaleString()}</span>
      </h3>
      <ul className="divide-y divide-line rounded-md border border-line bg-bg-0">
        {files.map((file, index) => {
          const path = file.newPath ?? file.oldPath ?? 'Unknown path'
          return (
            <li key={index}>
              <button type="button" onClick={() => goToFile(index)}
                className="flex w-full items-start gap-2 px-2.5 py-2 text-left outline-offset-[-2px] hover:bg-bg-2">
                <Icon name="file" className="mt-0.5 text-fg-2" />
                <span className="min-w-0 flex-1 font-mono wrap-anywhere">{path}</span>
                <FileCounts file={file} />
              </button>
            </li>
          )
        })}
      </ul>
      {files.map((file, index) => {
        const path = file.newPath ?? file.oldPath ?? 'Unknown path'
        return (
          <section key={index} className="mt-3 min-w-0 rounded-md border border-line bg-bg-0">
            <h4 tabIndex={-1} ref={(heading) => {
              if (heading) headings.current.set(index, heading)
              else headings.current.delete(index)
            }} className="flex scroll-mt-2 flex-wrap items-center gap-x-2 gap-y-1 border-b border-line px-3 py-2 font-medium outline-offset-[-2px]">
              <Icon name="diff" className="text-fg-2" />
              <code className="min-w-0 flex-[1_1_10rem] wrap-anywhere">{path}</code>
              {file.status !== 'modified' && (
                <Chip tone={file.status === 'added' ? 'ok' : file.status === 'deleted' ? 'deny' : 'neutral'}
                  className="capitalize">{file.status}</Chip>
              )}
              {file.status === 'renamed' && file.oldPath && (
                <span className="w-full text-xs text-fg-2">From <code className="wrap-anywhere">{file.oldPath}</code></span>
              )}
            </h4>
            <FilePatch key={path} file={file} path={path} />
          </section>
        )
      })}
    </div>
  )
}
