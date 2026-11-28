import { useId, useLayoutEffect, useRef } from 'react'
import type { ReactNode } from 'react'
import { cn } from '../../lib/cn.ts'

interface DialogProps {
  open: boolean
  onClose: () => void
  title: string
  description?: string
  children: ReactNode
  className?: string
}

export function Dialog({ open, onClose, title, description, children, className }: DialogProps) {
  const dialog = useRef<HTMLDialogElement>(null)
  const invoker = useRef<HTMLElement | null>(null)
  const titleId = useId()
  const descriptionId = useId()

  function returnFocus() {
    invoker.current?.focus()
    invoker.current = null
  }

  useLayoutEffect(() => {
    const node = dialog.current
    if (!node) return
    if (open && !node.open) {
      invoker.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
      node.showModal()
    }
    if (!open && node.open) {
      node.close()
      returnFocus()
    }
  }, [open])

  return (
    <dialog
      ref={dialog} className={cn('am-dialog', className)} aria-labelledby={titleId}
      aria-describedby={description ? descriptionId : undefined}
      onCancel={(event) => { event.preventDefault(); onClose() }}
      onClose={(event) => {
        if (event.currentTarget.open || !open) return
        returnFocus()
        onClose()
      }}
    >
      <h2 id={titleId} className="text-base font-semibold">{title}</h2>
      {description && <p id={descriptionId} className="mt-1 text-fg-2">{description}</p>}
      {children}
    </dialog>
  )
}
