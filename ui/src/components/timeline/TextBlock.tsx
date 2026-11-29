export function TextBlock({ text, streaming }: { text: string; streaming: boolean }) {
  return (
    <p className="assistant-text whitespace-pre-wrap wrap-anywhere">
      {text}{streaming && <span className="streaming-caret" aria-hidden="true" />}
    </p>
  )
}
