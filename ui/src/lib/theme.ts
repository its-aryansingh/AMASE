import { useEffect, useState } from 'react'

type Theme = 'dark' | 'light'
const themeKey = 'amase-theme'
const scheme = '(prefers-color-scheme: light)'

function storedTheme(): Theme | undefined {
  try {
    const value = localStorage.getItem(themeKey)
    return value === 'dark' || value === 'light' ? value : undefined
  } catch {
    return undefined
  }
}

export function initializeTheme() {
  const theme = storedTheme() ?? (typeof globalThis.matchMedia === 'function' ? undefined : 'dark')
  if (theme) document.documentElement.dataset.theme = theme
}

export function useTheme() {
  const [manual, setManual] = useState(storedTheme)
  const [system, setSystem] = useState<Theme>(() => globalThis.matchMedia?.(scheme).matches ? 'light' : 'dark')
  useEffect(() => {
    const media = globalThis.matchMedia?.(scheme)
    if (!media) return
    const update = () => setSystem(media.matches ? 'light' : 'dark')
    media.addEventListener('change', update)
    update()
    return () => media.removeEventListener('change', update)
  }, [])

  const theme = manual ?? system
  function toggle() {
    const next = theme === 'dark' ? 'light' : 'dark'
    setManual(next)
    document.documentElement.dataset.theme = next
    try {
      localStorage.setItem(themeKey, next)
    } catch {
      // The selected theme still applies to the current page.
    }
  }
  return { theme, toggle }
}
