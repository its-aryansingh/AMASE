import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'

export function UnauthorizedView({ onRetry }: { onRetry: () => void }) {
  return (
    <main className="grid min-h-dvh place-items-center bg-bg-0 p-6">
      <section aria-labelledby="unauthorized-title" className="grid w-full max-w-md justify-items-center gap-3 rounded-lg border border-line bg-bg-1 p-7 text-center shadow-[var(--panel-shadow)]">
        <span className="timeline-empty-icon"><Icon name="shield" size={20} /></span>
        <h1 id="unauthorized-title" className="text-lg font-semibold text-fg-1">Open AMASE from its sign-in link</h1>
        <p className="text-fg-2">
          Run <code>amase serve</code> and open the URL it prints (it ends in <code>?t=…</code>). This page has no session.
        </p>
        <Button className="mt-2" variant="primary" onClick={onRetry}>Retry</Button>
      </section>
    </main>
  )
}
