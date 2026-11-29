const numbers = new Intl.NumberFormat()
const decimals = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })
const dollars = new Intl.NumberFormat('en-US', {
  style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: 4,
})

export const count = (value: number) => numbers.format(value)
export const decimal = (value: number) => decimals.format(value)
export const usd = (value: number) => dollars.format(value)

export function duration(ms: number) {
  if (ms < 1000) return count(ms) + ' ms'
  if (ms < 60_000) return decimal(ms / 1000) + ' s'
  const seconds = Math.floor(ms / 1000)
  return Math.floor(seconds / 60) + 'm ' + (seconds % 60) + 's'
}

export function relativeAge(now: number, timestamp: string) {
  const seconds = Math.floor(Math.max(0, now - Date.parse(timestamp)) / 1000)
  if (!Number.isFinite(seconds) || seconds < 5) return 'just now'
  if (seconds < 60) return seconds + 's ago'
  if (seconds < 3600) return Math.floor(seconds / 60) + 'm ago'
  if (seconds < 86_400) return Math.floor(seconds / 3600) + 'h ago'
  return Math.floor(seconds / 86_400) + 'd ago'
}

export function repoName(path: string) {
  return path.split(/[\\/]/).filter(Boolean).at(-1) ?? path
}

export function harnessIcon(harness: string) {
  return harness === 'claude' || harness === 'codex' || harness === 'acp' ? harness : 'terminal'
}
