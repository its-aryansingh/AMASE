import type { ProjectedApproval } from '../../state/model.ts'

export function approvalOutcome(approval: ProjectedApproval) {
  const by = approval.by || 'human'
  switch (approval.state) {
    case 'pending': return { verdict: 'escalate', actor: '', label: 'Needs approval' }
    case 'approved': return { verdict: 'allow', actor: by, label: 'Approved by ' + by }
    case 'denied': return { verdict: 'deny', actor: by, label: 'Denied by ' + by }
    case 'timed_out': return { verdict: 'deny', actor: 'timeout', label: 'Approval timed out' }
    case 'expired':
      return approval.resolutionReason === 'withdrawn'
        ? { verdict: 'deny', actor: 'withdrawn', label: 'Approval withdrawn' }
        : {
          verdict: 'deny', actor: 'expired',
          label: approval.resolutionReason === 'daemon_crash' || approval.resolutionReason === 'daemon_restart'
            ? 'Approval expired after restart' : 'Approval expired',
        }
    default: return { verdict: 'deny', actor: by, label: approval.state }
  }
}
