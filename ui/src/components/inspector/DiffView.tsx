import { useEffect, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { mapApiError } from '../../api/errors.ts'
import { cn } from '../../lib/cn.ts'
import { parseDiff } from '../../lib/diff.ts'
import type { DiffFile } from '../../lib/diff.ts'
import type { ProjectedTurn } from '../../state/model.ts'
import { Button } from '../primitives/Button.tsx'
import { Field } from '../primitives/Field.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Kbd } from '../primitives/Kbd.tsx'
import { Spinner } from '../primitives/Spinner.tsx'
import { DiffFiles } from './DiffFiles.tsx'

type DiffResult = { files: DiffFile[] } | { message: string; unavailable: boolean }

function TurnDiff({ api, taskId, turn }: { api: Api; taskId: string; turn: number }) {
  const [response, setResponse] = useState<{ api: Api; result: DiffResult }>()

  useEffect(() => {
    const controller = new AbortController()
    async function load() {
      try {
        const text = await api.diff(taskId, turn, controller.signal)
        if (!controller.signal.aborted) setResponse({ api, result: { files: parseDiff(text) } })
      } catch (error) {
        if (controller.signal.aborted) return
        const { message, notReady } = mapApiError(error, 'diff', 'The diff could not be loaded.')
        setResponse({ api, result: { message, unavailable: notReady } })
      }
    }
    void load()
    return () => controller.abort()
  }, [api, taskId, turn])

  const result = response?.api === api ? response.result : undefined
  if (result && 'files' in result && result.files.length) return <DiffFiles files={result.files} />

  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-4">
      {!result ? (
        <div className="rounded-md border border-line bg-bg-0 p-3"><Spinner label="Loading changes…" /></div>
      ) : 'message' in result ? (
        <div role="status" className={cn('flex items-start gap-2 rounded-md border p-3',
          result.unavailable ? 'border-line bg-bg-0 text-fg-2' : 'border-deny-line bg-deny-bg')}>
          <Icon name={result.unavailable ? 'diff' : 'alert'} className={cn('mt-0.5', !result.unavailable && 'text-deny')} />
          <p className="min-w-0 whitespace-pre-wrap wrap-anywhere">{result.message}</p>
        </div>
      ) : (
        <p role="status" className="flex items-center gap-2 rounded-md border border-line bg-bg-0 p-3 text-fg-2">
          <Icon name="diff" /> No changes in this turn
        </p>
      )}
    </div>
  )
}

interface DiffViewProps {
  api: Api
  taskId: string
  turns: readonly ProjectedTurn[]
  turn?: ProjectedTurn
  running: boolean
  onTurnChange: (turn: number) => void
  onRewind: () => void
}

export function DiffView({ api, taskId, turns, turn, running, onTurnChange, onRewind }: DiffViewProps) {
  if (!turn) return <p className="px-4 py-3 text-fg-2">This task has no turns yet.</p>

  const pre = turn.checkpoints?.pre
  const post = turn.checkpoints?.post
  const waiting = turn.status === 'running' && !post
  return (
    <>
      <div className="shrink-0 px-4 py-3">
        <Field as="select" label="Turn" control={{
          value: turn.n, onChange: (event) => onTurnChange(Number(event.currentTarget.value)),
          className: 'bg-bg-2 font-mono',
        }}>
          {turns.map((item) => <option key={item.n} value={item.n}>Turn {item.n}</option>)}
        </Field>
        {(pre || post) && (
          <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-fg-2">
            {pre && <span>pre <code className="text-fg-1" title={pre}>{pre.slice(0, 7)}</code></span>}
            {post && <span>post <code className="text-fg-1" title={post}>{post.slice(0, 7)}</code></span>}
          </div>
        )}
      </div>
      {waiting
        ? <p role="status" className="flex-1 px-4 pb-4 text-fg-2">Changes will appear when the turn finishes.</p>
        : <TurnDiff key={JSON.stringify([turn.session, turn.n, post])} api={api} taskId={taskId} turn={turn.n} />}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3">
        <Button size="sm" onClick={onRewind} disabled={!pre || running} aria-keyshortcuts={pre && !running ? 'r' : undefined}>
          <Icon name="rewind" /> Rewind to turn {turn.n} pre… {pre && !running && <Kbd aria-hidden="true">r</Kbd>}
        </Button>
        {running ? <span className="text-xs text-fg-2">Turn in progress</span>
          : !pre && <span className="text-xs text-fg-2">No pre checkpoint</span>}
      </div>
    </>
  )
}
