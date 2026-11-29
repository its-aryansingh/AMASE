import { useEffect, useState } from 'react'

function useMedia(query: string) {
  const [matches, setMatches] = useState(() => matchMedia(query).matches)
  useEffect(() => {
    const media = matchMedia(query)
    const change = () => setMatches(media.matches)
    media.addEventListener('change', change)
    change()
    return () => media.removeEventListener('change', change)
  }, [query])
  return matches
}

function isEditing(target: EventTarget | null) {
  return target instanceof HTMLElement && Boolean(target.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), dialog'))
}

export function usePanes() {
  const wide = useMedia('(min-width: 1440px)')
  const narrow = !useMedia('(min-width: 1200px)')
  const [sidebar, setSidebar] = useState<boolean>()
  const [inspector, setInspector] = useState<boolean>()
  const showSidebar = sidebar ?? !narrow
  const inspectorRequested = inspector ?? wide
  const showInspector = inspectorRequested && !(narrow && showSidebar)

  useEffect(() => {
    if (narrow && showSidebar && inspectorRequested) setInspector(false)
  }, [narrow, showSidebar, inspectorRequested])

  function toggleSidebar() {
    setSidebar(!showSidebar)
    if (narrow && !showSidebar) setInspector(false)
  }

  function toggleInspector() {
    setInspector(!showInspector)
    if (narrow && !showInspector) setSidebar(false)
  }

  useEffect(() => {
    function keydown(event: KeyboardEvent) {
      if (event.defaultPrevented || event.repeat || event.metaKey || event.ctrlKey || event.altKey || isEditing(event.target)) return
      if (event.key === '[') {
        event.preventDefault()
        setSidebar(!showSidebar)
        if (narrow && !showSidebar) setInspector(false)
      }
      if (event.key === ']') {
        event.preventDefault()
        setInspector(!showInspector)
        if (narrow && !showInspector) setSidebar(false)
      }
      if (event.key === 'Escape') {
        if (!wide && showInspector) setInspector(false)
        if (narrow && showSidebar) setSidebar(false)
      }
    }
    window.addEventListener('keydown', keydown)
    return () => window.removeEventListener('keydown', keydown)
  }, [narrow, wide, showSidebar, showInspector])

  return { showSidebar, showInspector, toggleSidebar, toggleInspector, narrow }
}
