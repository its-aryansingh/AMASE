import { useCallback, useEffect, useState } from 'react'
import { registerKey } from '../../lib/keys.ts'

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

  const closeSidebar = useCallback(() => setSidebar(false), [])
  const toggleSidebar = useCallback(() => {
    setSidebar(!showSidebar)
    if (narrow && !showSidebar) setInspector(false)
  }, [narrow, showSidebar])

  const toggleInspector = useCallback(() => {
    setInspector(!showInspector)
    if (narrow && !showInspector) setSidebar(false)
  }, [narrow, showInspector])

  useEffect(() => {
    const dispose = [
      registerKey('[', toggleSidebar),
      registerKey(']', toggleInspector),
      registerKey('Escape', () => {
        const pane = showInspector ? 'inspector' : 'sidebar'
        if (showInspector) setInspector(false)
        else closeSidebar()
        document.querySelector<HTMLButtonElement>('[aria-controls="workspace-' + pane + '"]')?.focus()
      }, { when: () => (!wide && showInspector) || (narrow && showSidebar) }),
    ]
    return () => dispose.forEach((unregister) => unregister())
  }, [closeSidebar, narrow, wide, showSidebar, showInspector, toggleSidebar, toggleInspector])

  return { showSidebar, showInspector, toggleSidebar, toggleInspector, closeSidebar, narrow }
}
