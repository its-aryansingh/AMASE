import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { registerKey } from '../../lib/keys.ts'

function viewportLayout() {
  if (innerWidth >= 1440) return 'columns'
  if (innerWidth >= 1200) return 'drawer'
  return 'narrow'
}

function useLayout() {
  const [layout, setLayout] = useState(viewportLayout)
  useEffect(() => {
    const resize = () => setLayout(viewportLayout())
    window.addEventListener('resize', resize)
    resize()
    return () => window.removeEventListener('resize', resize)
  }, [])
  return layout
}

export function usePanes(startInCompare = false) {
  const layout = useLayout()
  const wide = layout === 'columns'
  const narrow = layout === 'narrow'
  const [sidebar, setSidebar] = useState<boolean>()
  const [inspector, setInspector] = useState<boolean>()
  const showSidebar = sidebar ?? !narrow
  const inspectorRequested = inspector ?? (wide && !startInCompare)
  const showInspector = inspectorRequested && !(narrow && showSidebar)

  const previous = useRef({ narrow, showSidebar, showInspector })

  useLayoutEffect(() => {
    const before = previous.current
    const keepSidebar = narrow && !before.narrow && before.showSidebar && before.showInspector
    if (keepSidebar) setSidebar(true)
    if (keepSidebar || (narrow && showSidebar && inspectorRequested)) setInspector(false)
    previous.current = { narrow, showSidebar, showInspector }
  }, [narrow, showSidebar, showInspector, inspectorRequested])

  const closeSidebar = useCallback(() => setSidebar(false), [])
  const closeInspector = useCallback(() => setInspector(false), [])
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
        if (showInspector) closeInspector()
        else closeSidebar()
        document.querySelector<HTMLButtonElement>('[aria-controls="workspace-' + pane + '"]')?.focus()
      }, { when: () => (!wide && showInspector) || (narrow && showSidebar) }),
    ]
    return () => dispose.forEach((unregister) => unregister())
  }, [closeInspector, closeSidebar, narrow, wide, showSidebar, showInspector, toggleSidebar, toggleInspector])

  return {
    showSidebar, showInspector, toggleSidebar, toggleInspector, closeSidebar, closeInspector, narrow,
    inspectorDrawer: !wide && showInspector,
  }
}
