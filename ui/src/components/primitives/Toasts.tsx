import { Button } from './Button.tsx'
import type { ChipTone } from './Chip.tsx'
import { Icon } from './Icon.tsx'

export interface Toast {
  id: string
  message: string
  tone?: ChipTone
  urgent?: boolean
}

export function Toasts({ items, onDismiss }: { items: readonly Toast[]; onDismiss: (id: string) => void }) {
  return (
    <div className="am-toasts">
      <div role="status" className="sr-only">{items.filter((item) => !item.urgent).map((item) => item.message).join('. ')}</div>
      <div role="alert" className="sr-only">{items.filter((item) => item.urgent).map((item) => item.message).join('. ')}</div>
      {items.map(({ id, message, tone }) => (
        <div className="am-toast" key={id} data-tone={tone}>
          <span aria-hidden="true">{message}</span>
          <Button variant="ghost" size="sm" aria-label={'Dismiss ' + message} onClick={() => onDismiss(id)}>
            <Icon name="x" />
          </Button>
        </div>
      ))}
    </div>
  )
}
