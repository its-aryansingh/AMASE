import { useEffect, useState } from 'react'
import { ApiError } from '../../api/client.ts'
import type { Api, AuditResult } from '../../api/client.ts'
import { useStore } from '../../state/store.ts'

type Audit = { result: AuditResult } | { error: string }

export function useAudit(api: Api, retryVersion: number) {
  const completion = useStore((state) => state.lastCompletionSeq)
  const [audit, setAudit] = useState<{ api: Api; completion?: number; retryVersion: number; value: Audit }>()
  useEffect(() => {
    const controller = new AbortController()
    function publish(value: Audit) {
      if (!controller.signal.aborted) setAudit({ api, completion, retryVersion, value })
    }
    void api.verify(controller.signal).then(
      (result) => publish({ result }),
      (error: unknown) => publish({ error: error instanceof ApiError ? error.message : 'Could not verify the ledger.' }),
    )
    return () => controller.abort()
  }, [api, completion, retryVersion])

  if (audit?.api === api && audit.completion === completion && audit.retryVersion === retryVersion) return audit.value
}
