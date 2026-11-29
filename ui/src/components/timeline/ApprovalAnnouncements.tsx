import { useEffect, useRef, useState } from 'react'
import type { ProjectedApproval } from '../../state/model.ts'
import { pendingApprovals } from '../../state/selectors.ts'
import { useStore } from '../../state/store.ts'

export function ApprovalAnnouncements() {
  const approvals = useStore((state) => state.approvals)
  const tasks = useStore((state) => state.tasks)
  const seen = useRef(new Set<string>())
  const [announcements, setAnnouncements] = useState<readonly ProjectedApproval[]>([])

  useEffect(() => {
    const fresh = pendingApprovals({ approvals }).filter(({ id }) => !seen.current.has(id))
    if (!fresh.length) return
    for (const { id } of fresh) seen.current.add(id)
    setAnnouncements(fresh)
  }, [approvals])

  return (
    <div className="sr-only" aria-live="assertive" aria-atomic="true">
      {announcements.map((approval) => <span key={approval.id}>Approval required for {approval.tool}
        {tasks.get(approval.task)?.prompt && ' in ' + tasks.get(approval.task)?.prompt}. </span>)}
    </div>
  )
}
