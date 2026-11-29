import { useEffect } from 'react'
import { registerKey } from '../../lib/keys.ts'
import { useTheme } from '../../lib/theme.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'

export function ThemeButton() {
  const { theme, toggle } = useTheme()
  useEffect(() => registerKey('t', toggle), [toggle])

  const target = theme === 'dark' ? 'light' : 'dark'
  return (
    <Button variant="ghost" size="sm" className="pane-toggle" onClick={toggle}
      aria-label={'Switch to ' + target + ' theme'} aria-keyshortcuts="t" title={'Switch to ' + target + ' theme (t)'}>
      <Icon name={theme === 'dark' ? 'sun' : 'moon'} />
    </Button>
  )
}
