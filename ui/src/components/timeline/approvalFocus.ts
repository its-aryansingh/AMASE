import { useContext, useEffect } from 'react'
import type { RefObject } from 'react'
import { registerKey } from '../../lib/keys.ts'
import { pendingApprovals } from '../../state/selectors.ts'
import { StoreContext } from '../../state/store.ts'

export function findApproval(root: HTMLElement, id: string) {
  return root.querySelector<HTMLElement>('[data-approval-id="' + CSS.escape(id) + '"]')
}

export function useApprovalKeys(task: string, scroll: RefObject<HTMLDivElement | null>) {
  const store = useContext(StoreContext)
  useEffect(() => {
    function target() {
      const root = scroll.current
      if (!root || !store || root.closest('[inert]')) return
      const focused = document.activeElement?.closest<HTMLElement>('[data-approval-id]')
      if (focused && root.contains(focused)) return focused
      const first = pendingApprovals(store.getSnapshot()).find((approval) => approval.task === task)
      return first && findApproval(root, first.id)
    }

    const approve = () => target()?.querySelector<HTMLButtonElement>('[data-approve]:enabled')
    const reason = () => target()?.querySelector<HTMLInputElement>('[data-denial-reason]:enabled')
    const unregisterApprove = registerKey('a', () => approve()?.click(), { when: () => !!approve() })
    const unregisterDeny = registerKey('d', () => reason()?.focus(), { when: () => !!reason() })
    return () => { unregisterApprove(); unregisterDeny() }
  }, [scroll, store, task])
}
