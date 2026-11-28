import { useTheme } from '../../lib/theme.ts'
import { Button } from '../primitives/Button.tsx'
import { Icon } from '../primitives/Icon.tsx'

export function ThemeButton() {
  const { theme, toggle } = useTheme()
  const target = theme === 'dark' ? 'light' : 'dark'
  return (
    <Button variant="ghost" size="sm" className="pane-toggle" onClick={toggle} aria-label={'Switch to ' + target + ' theme'} title={'Switch to ' + target + ' theme'}>
      <Icon name={theme === 'dark' ? 'sun' : 'moon'} />
    </Button>
  )
}
