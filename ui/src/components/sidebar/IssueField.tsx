import { useLayoutEffect, useRef, useState } from 'react'
import type { Api } from '../../api/client.ts'
import { apiErrorToast } from '../../api/errors.ts'
import { isIssueUrl, issuePrompt } from '../../api/issue.ts'
import type { Issue } from '../../api/types.ts'
import { Button } from '../primitives/Button.tsx'
import { Field } from '../primitives/Field.tsx'
import { Spinner } from '../primitives/Spinner.tsx'

export function IssueLink({ issue }: { issue: Pick<Issue, 'url' | 'number' | 'title'> }) {
  return <a className="issue-link" href={issue.url} target="_blank" rel="noreferrer">#{issue.number} {issue.title}</a>
}

export function IssueField({ api, issue, prompt, onIssue, onPrompt, onPending }: {
  api: Api
  issue?: Issue
  prompt: string
  onIssue: (issue?: Issue) => void
  onPrompt: (prompt: string) => void
  onPending: (pending: boolean) => void
}) {
  const [url, setUrl] = useState('')
  const [fetching, setFetching] = useState(false)
  const [replace, setReplace] = useState(false)
  const [error, setError] = useState<string>()
  const inFlight = useRef(false)
  const latestPrompt = useRef(prompt)
  useLayoutEffect(() => { latestPrompt.current = prompt }, [prompt])

  async function fetchIssue() {
    if (inFlight.current) return
    const link = url.trim()
    if (!isIssueUrl(link)) {
      setError('Paste a link like https://github.com/owner/repo/issues/123')
      return
    }
    inFlight.current = true
    setFetching(true)
    onPending(true)
    setError(undefined)
    try {
      const next = await api.resolveIssue(link)
      onIssue(next)
      if (latestPrompt.current.trim()) setReplace(true)
      else onPrompt(issuePrompt(next))
    } catch (error: unknown) {
      setError(apiErrorToast(error, 'resolveIssue', 'Could not fetch the issue. Try again.'))
    } finally {
      inFlight.current = false
      setFetching(false)
      onPending(false)
    }
  }

  if (issue) return (
    <div className="grid gap-2">
      <span className="font-medium">GitHub issue</span>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <IssueLink issue={issue} />
        <Button variant="ghost" aria-label="Remove GitHub issue" onClick={() => { onIssue(); setReplace(false) }}>×</Button>
      </div>
      {replace && <div className="issue-confirm" role="group" aria-label="Replace the current prompt?">
        <span>Replace the current prompt?</span>
        <Button onClick={() => { onPrompt(issuePrompt(issue)); setReplace(false) }}>Replace</Button>
        <Button variant="ghost" onClick={() => setReplace(false)}>Keep mine</Button>
      </div>}
    </div>
  )
  return (
    <div className="issue-fetch">
      <Field label="GitHub issue (optional)" error={error} control={{
        value: url, disabled: fetching, inputMode: 'url', autoComplete: 'off',
        placeholder: 'https://github.com/owner/repo/issues/123',
        onChange: (event) => { setUrl(event.target.value); setError(undefined) },
        onKeyDown: (event) => {
          if (event.key === 'Enter' && !event.ctrlKey && !event.metaKey && !event.nativeEvent.isComposing) {
            event.preventDefault()
            void fetchIssue()
          }
        },
      }} />
      <Button disabled={fetching || !url.trim()} onClick={() => { void fetchIssue() }}>
        {fetching ? <><Spinner /> Fetching…</> : 'Fetch'}
      </Button>
    </div>
  )
}
