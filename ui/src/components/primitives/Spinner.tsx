export function Spinner({ label }: { label?: string }) {
  return (
    <span className="inline-flex items-center gap-2 text-fg-2" role={label ? 'status' : undefined}>
      <span className="am-spinner" aria-hidden="true" />
      {label && <span>{label}</span>}
    </span>
  )
}
