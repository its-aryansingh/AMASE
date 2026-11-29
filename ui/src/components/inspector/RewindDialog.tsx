import { useEffect, useRef, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { ApiError } from '../../api/client.ts'
import type { RewindPerformedData } from '../../api/types.ts'
import { Button } from '../primitives/Button.tsx'
import { Dialog } from '../primitives/Dialog.tsx'
import { Icon } from '../primitives/Icon.tsx'
import { Spinner } from '../primitives/Spinner.tsx'

export interface RewindTarget {
  taskId: string
  turn: number
  pre: string
}

type RewindOutcome =
  | { kind: 'pending' }
  | { kind: 'error'; message: string }
  | { kind: 'success'; result: RewindPerformedData }

function ResultFiles({ label, paths }: { label: string; paths?: string[] }) {
  return (
    <div>
      <h3 className="text-xs font-medium text-fg-2">{label} ({paths?.length ?? 0})</h3>
      {paths?.length ? (
        <ul className="mt-1 space-y-1">
          {paths.map((path) => <li key={path}><code className="wrap-anywhere">{path}</code></li>)}
        </ul>
      ) : <p className="text-xs text-fg-2">None</p>}
    </div>
  )
}

function RewindResult({ result }: { result: RewindPerformedData }) {
  return (
    <div className="mt-4 space-y-3">
      <p role="status" className="flex items-center gap-2 font-medium text-ok">
        <Icon name="check" /> Rewind complete
      </p>
      <div className="grid grid-cols-2 gap-3 rounded-md border border-line bg-bg-0 p-3">
        <ResultFiles label="Restored" paths={result.restored} />
        <ResultFiles label="Removed" paths={result.removed} />
      </div>
      <dl className="rounded-md border border-line bg-bg-2 p-3">
        <dt className="mb-1 text-xs font-medium text-fg-2">Undo ref</dt>
        <dd><code className="wrap-anywhere select-all">{result.undo_ref}</code></dd>
      </dl>
    </div>
  )
}

interface RewindDialogProps {
  api: Api
  target?: RewindTarget
  onClose: () => void
}

export function RewindDialog({ api, target, onClose }: RewindDialogProps) {
  const [request, setRequest] = useState<{ target: RewindTarget; outcome: RewindOutcome }>()
  const outcome = request?.target === target ? request?.outcome : undefined
  const pending = outcome?.kind === 'pending'
  const done = useRef<HTMLButtonElement>(null)
  const errorAlert = useRef<HTMLParagraphElement>(null)

  useEffect(() => {
    if (outcome?.kind === 'success') done.current?.focus()
    if (outcome?.kind === 'error') errorAlert.current?.focus()
  }, [outcome])

  function finish(target: RewindTarget, outcome: RewindOutcome) {
    setRequest((current) => current?.target === target ? { target, outcome } : current)
  }

  async function submit() {
    if (!target || pending || outcome?.kind === 'success') return
    setRequest({ target, outcome: { kind: 'pending' } })
    try {
      const result = await api.rewind(target.taskId, { to_turn: target.turn, phase: 'pre' })
      finish(target, { kind: 'success', result })
    } catch (error) {
      finish(target, { kind: 'error', message: error instanceof ApiError ? error.message : 'The rewind could not be completed.' })
    }
  }

  function close() {
    if (!pending) onClose()
  }

  return (
    <Dialog open={Boolean(target)} onClose={close}
      title={target ? 'Rewind to turn ' + target.turn + ' (pre)' : 'Rewind'}
      description={target && outcome?.kind !== 'success'
        ? 'Files will be restored to the pre ' + target.pre.slice(0, 7) + ' checkpoint. An undo ref will be kept.'
        : undefined}>
      {outcome?.kind === 'success' ? (
        <>
          <RewindResult result={outcome.result} />
          <div className="mt-4 flex justify-end"><Button ref={done} onClick={close}>Done</Button></div>
        </>
      ) : target && (
        <>
          {outcome?.kind === 'error' && (
            <p ref={errorAlert} tabIndex={-1} role="status"
              className="mt-3 rounded-md border border-deny-line bg-deny-bg p-3 whitespace-pre-wrap wrap-anywhere">
              {outcome.message}
            </p>
          )}
          <div className="mt-5 flex flex-wrap justify-end gap-2">
            <Button variant="ghost" onClick={close} disabled={pending}>Cancel</Button>
            <Button variant="danger" onClick={() => void submit()} disabled={pending}>
              {pending ? <Spinner label="Rewinding…" /> : <><Icon name="rewind" /> Rewind</>}
            </Button>
          </div>
        </>
      )}
    </Dialog>
  )
}
