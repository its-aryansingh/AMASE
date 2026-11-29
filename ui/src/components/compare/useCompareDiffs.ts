import { useEffect, useMemo, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { parseDiff } from '../../lib/diff.ts'
import type { DiffFile } from '../../lib/diff.ts'
import { unionChangedFiles } from '../../state/compareMetrics.ts'
import type { ProjectedTask } from '../../state/model.ts'

type Outcome = { files: DiffFile[] } | { files: null }
const cache = new WeakMap<Api, Map<string, Promise<Outcome>>>()

function loadDiff(api: Api, task: string, turn: number) {
  let entries = cache.get(api)
  if (!entries) { entries = new Map(); cache.set(api, entries) }
  const key = JSON.stringify([task, turn])
  const known = entries.get(key)
  if (known) return known
  const request = api.diff(task, turn).then(
    (diff): Outcome => ({ files: parseDiff(diff) }),
    (): Outcome => ({ files: null }),
  )
  entries.set(key, request)
  return request
}

export function useCompareDiffs(api: Api, task: ProjectedTask) {
  const turns = useMemo(() => task.turns
    .filter((turn) => turn.status !== 'running' && (turn.checkpoints?.post || turn.checkpoints?.['post-crash']))
    .map((turn) => turn.n), [task.turns])
  const [results, setResults] = useState<ReadonlyMap<number, Outcome>>(new Map())

  useEffect(() => {
    let active = true
    for (const n of turns) {
      void loadDiff(api, task.id, n).then((outcome) => {
        if (active) setResults((current) => current.get(n) === outcome ? current : new Map(current).set(n, outcome))
      })
    }
    return () => { active = false }
  }, [api, task.id, turns])

  const diffs = turns.map((n) => results.get(n))
  return {
    ...unionChangedFiles(diffs.flatMap((diff) => diff?.files ? [diff.files] : [])),
    loading: diffs.includes(undefined),
    unavailable: diffs.some((diff) => diff?.files === null),
  }
}
