import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '../../api/client.ts'
import type { Api, AuditResult } from '../../api/client.ts'
import { useStore } from '../../state/store.ts'

export type AuditState =
  | { status: 'loading' }
  | { status: 'ready'; result: AuditResult }
  | { status: 'unavailable'; error: string; retryable: boolean }

export function useAudit(api: Api, retryVersion: number, helloVersion: number) {
  const completion = useStore((state) => state.lastCompletionSeq)
  const [manualAttempt, setManualAttempt] = useState(0)
  const [audit, setAudit] = useState<{
    api: Api
    completion?: number
    retryVersion: number
    helloVersion: number
    manualAttempt: number
    value: AuditState
  }>()

  const retry = useCallback(() => {
    setManualAttempt((value) => value + 1)
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    function publish(value: AuditState) {
      if (!controller.signal.aborted) {
        setAudit({ api, completion, retryVersion, helloVersion, manualAttempt, value })
      }
    }
    void api.verify(controller.signal).then(
      (result) => publish({ status: 'ready', result }),
      (error: unknown) => {
        if (error instanceof ApiError && error.code === 'not_ready') {
          publish({ status: 'unavailable', error: error.message, retryable: false })
          return
        }
        publish({
          status: 'unavailable',
          error: error instanceof ApiError ? error.message : 'Could not verify the ledger.',
          retryable: true,
        })
      },
    )
    return () => controller.abort()
  }, [api, completion, retryVersion, helloVersion, manualAttempt])

  const current =
    audit?.api === api &&
    audit.completion === completion &&
    audit.retryVersion === retryVersion &&
    audit.helloVersion === helloVersion &&
    audit.manualAttempt === manualAttempt
      ? audit.value
      : { status: 'loading' as const }

  return { ...current, retry }
}
