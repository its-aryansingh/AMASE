import { useEffect, useState } from 'react'
import { ApiError } from '../../api/client.ts'
import type { Api, AuditResult } from '../../api/client.ts'
import { useStore } from '../../state/store.ts'

type Audit = { result: AuditResult } | { error: string }

export function useAudit(api: Api, retryVersion: number) {
  const completion = useStore((state) => state.lastCompletionSeq)
  const [audit, setAudit] = useState<Audit>()
  useEffect(() => {
    const controller = new AbortController()
    void api.verify(controller.signal).then(
      (result) => { if (!controller.signal.aborted) setAudit({ result }) },
      (error: unknown) => {
        if (!controller.signal.aborted) setAudit({ error: error instanceof ApiError ? error.message : 'Could not verify the ledger.' })
      },
    )
    return () => controller.abort()
  }, [api, completion, retryVersion])

  return audit
}
