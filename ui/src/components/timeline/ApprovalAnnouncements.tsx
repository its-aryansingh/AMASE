import { useEffect, useRef, useState } from 'react'
import type { ProjectedApproval } from '../../state/model.ts'
import { useStore } from '../../state/store.ts'
import { approvalOutcome } from './approvalStatus.ts'

export function ApprovalAnnouncements() {
  const approvals = useStore((state) => state.approvals)
  const tasks = useStore((state) => state.tasks)
  const seen = useRef<typeof approvals>(new Map())
  const [announcements, setAnnouncements] = useState<readonly ProjectedApproval[]>([])

  useEffect(() => {
    const previous = seen.current
    seen.current = approvals
    const fresh = [...approvals.values()].filter((approval) => {
      const before = previous.get(approval.id)
      return approval.state === 'pending' ? !before : before?.state === 'pending'
    })
    if (!fresh.length) return
    setAnnouncements(fresh)
  }, [approvals])

  return (
    <div className="sr-only" aria-live="assertive" aria-atomic="true">
      {announcements.map((approval) => {
        const task = tasks.get(approval.task)?.prompt
        const label = approval.state === 'pending' ? 'Approval required' : approvalOutcome(approval).label
        return <span key={approval.id}>{label} for {approval.tool}{task && ' in ' + task}. </span>
      })}
    </div>
  )
}
