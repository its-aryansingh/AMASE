import { cn } from '../../lib/cn.ts'

const glyphs = {
  claude: 'M10 2.5v15M2.5 10h15M4.7 4.7l10.6 10.6m0-10.6L4.7 15.3M7.1 3l5.8 14m4.1-9.9L3 12.9',
  codex: 'm10 2.5 7 4v7l-7 4-7-4v-7l7-4Zm0 5-2 2.5 2 2.5m2-2.5h2',
  acp: 'M5 3H3v14h2m10-14h2v14h-2m-7-3 2-8 2 8m-3.5-2h3',
  play: 'M6 3.5 16 10l-10 6.5v-13Z',
  stop: 'M5 5h10v10H5z',
  check: 'm4 10 4 4 8-8',
  x: 'm5 5 10 10m0-10L5 15',
  alert: 'M9 3.7a1.1 1.1 0 0 1 2 0l6.6 11.6a1 1 0 0 1-.9 1.5H3.3a1 1 0 0 1-.9-1.5L9 3.7ZM10 8v3m0 2.6v.1',
  clock: 'M10 2.7a7.3 7.3 0 1 0 0 14.6 7.3 7.3 0 0 0 0-14.6Zm0 3.5V10l2.7 1.8',
  shield: 'm10 2.8 6 2.6V10c0 3.1-2.6 5.4-6 7.2C6.6 15.4 4 13.1 4 10V5.4l6-2.6Zm-2.4 7.3 1.5 1.6 3.3-3.3',
  'git-branch': 'M6 7v6m2 2c4 0 6-2 6-6V7M6 3a2 2 0 1 0 0 4 2 2 0 0 0 0-4Zm0 10a2 2 0 1 0 0 4 2 2 0 0 0 0-4Zm8-10a2 2 0 1 0 0 4 2 2 0 0 0 0-4Z',
  'git-commit': 'M2 10h4.5m7 0H18m-8-3.5a3.5 3.5 0 1 0 0 7 3.5 3.5 0 0 0 0-7Z',
  rewind: 'M3 5v4h4M3.7 9a6.4 6.4 0 1 1 1.2 5.4M10 6.5v4l2 1.4',
  diff: 'M5 3h7l3 3v11H5V3Zm7 0v3h3M8 9h4m-2-2v4m-2 3h4',
  pin: 'M7 3.5h6M8 3.5l-.5 5-2 2V12h9v-1.5l-2-2-.5-5M10 12v5',
  signal: 'M2 11h3l2-5 3 9 3-10 2 6h3',
  terminal: 'M3 4h14v12H3V4Zm3 4 2 2-2 2m4 0h4',
  file: 'M5 3h7l3 3v11H5V3Zm7 0v3h3m-7 4h4m-4 3h4',
  folder: 'M3 6h5l2 2h7v8H3V6Z',
  search: 'M8.6 4a4.6 4.6 0 1 0 0 9.2 4.6 4.6 0 0 0 0-9.2Zm3.2 7.8L16 16',
  chevron: 'm7.5 5 5 5-5 5',
  plus: 'M10 4v12M4 10h12',
  keyboard: 'M3 5h14v10H3V5Zm3 3h.1m2.5 0h.1m2.5 0h.1m2.5 0h.1M6 11h.1m2.5 1h3m2.4-1h.1',
  sun: 'M10 6.5a3.5 3.5 0 1 0 0 7 3.5 3.5 0 0 0 0-7Zm0-4v1.3m0 12.4v1.3m7.5-7.5h-1.3M3.8 10H2.5m12.8-5.3-.9.9m-8.8 8.8-.9.9m10.6 0-.9-.9M5.6 5.6l-.9-.9',
  moon: 'M11.4 3.2A6.9 6.9 0 1 0 16.8 12a6.2 6.2 0 0 1-5.4-8.8Z',
  sidebar: 'M3 4h14v12H3V4Zm5 0v12',
  inspector: 'M3 4h14v12H3V4Zm9 0v12',
  compare: 'M3 4h5v12H3zm9 0h5v12h-5z',
  workspace: 'm3 6 7-3 7 3-7 3-7-3Zm0 4 7 3 7-3M3 14l7 3 7-3',
} as const

export type IconName = keyof typeof glyphs
export const iconNames = Object.keys(glyphs) as IconName[]

export function Icon({ name, size = 16, className }: { name: IconName; size?: 16 | 20; className?: string }) {
  return (
    <svg
      aria-hidden="true" focusable="false" className={cn('shrink-0', className)} width={size} height={size}
      viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5"
      strokeLinecap="round" strokeLinejoin="round"
    >
      <path d={glyphs[name]} vectorEffect="non-scaling-stroke" />
    </svg>
  )
}
