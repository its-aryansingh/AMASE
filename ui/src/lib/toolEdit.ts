import type { JsonValue } from '../api/types.ts'
import type { DiffHunk, DiffLine } from './diff.ts'

export interface ParsedToolEdit {
  filePath?: string
  rawPath?: string
  additions: number
  deletions: number
  hunks: DiffHunk[]
}

export interface CodexFileChange {
  path: string
  rawPath: string
  movePath?: string
  rawMovePath?: string
}

const claudeEditTools = new Set(['Edit', 'Write', 'MultiEdit', 'NotebookEdit'])
const pathKeys = ['filePath', 'file_path', 'notebook_path', 'path'] as const

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function readString(record: Record<string, unknown>, keys: readonly string[]): string | undefined {
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'string' && value.length > 0) return value
  }
  return undefined
}

function readNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined
}

function formatHunkHeader(oldStart?: number, oldLines?: number, newStart?: number, newLines?: number): string {
  if (oldStart === undefined || newStart === undefined) return ''
  const oldRange = oldLines !== undefined ? `${oldStart},${oldLines}` : String(oldStart)
  const newRange = newLines !== undefined ? `${newStart},${newLines}` : String(newStart)
  return `@@ -${oldRange} +${newRange} @@`
}

export function isClaudeEditTool(tool?: string): boolean {
  return tool !== undefined && claudeEditTools.has(tool)
}

export function isCodexFileChangeTool(tool?: string): boolean {
  return tool === 'fileChange' || tool === 'fileChange.grantRoot'
}

export function relativeToWorktree(filePath: string, worktree?: string): string {
  if (!filePath || !worktree) return filePath
  const normWorktree = worktree.replace(/\\/g, '/').replace(/\/+$/, '')
  if (!normWorktree) return filePath
  const normPath = filePath.replace(/\\/g, '/')
  const isWindows = /^[A-Za-z]:(?:\/|$)/.test(normWorktree)
    || /^[A-Za-z]:(?:\/|$)/.test(normPath)
    || worktree.includes('\\')
    || filePath.includes('\\')
  const cmpPath = isWindows ? normPath.toLowerCase() : normPath
  const cmpBase = isWindows ? normWorktree.toLowerCase() : normWorktree
  if (!cmpPath.startsWith(cmpBase + '/')) return filePath
  const rel = normPath.slice(normWorktree.length + 1).replace(/^\/+/, '')
  return rel || filePath
}

export function parseClaudeEditResult(outputPrefix?: string, worktree?: string): ParsedToolEdit | undefined {
  if (!outputPrefix) return undefined
  const trimmed = outputPrefix.trimStart()
  if (!trimmed.startsWith('{')) return undefined

  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed)
  } catch {
    return undefined
  }
  if (!isRecord(parsed)) return undefined

  const rawPath = readString(parsed, pathKeys)
  const rawPatch = parsed['structuredPatch']
  const hunks: DiffHunk[] = []
  let additions = 0
  let deletions = 0

  if (Array.isArray(rawPatch)) {
    for (const item of rawPatch) {
      if (!isRecord(item) || !Array.isArray(item['lines'])) continue
      const oldStart = readNumber(item['oldStart'])
      const oldLines = readNumber(item['oldLines'])
      const newStart = readNumber(item['newStart'])
      const newLines = readNumber(item['newLines'])
      let oldNo = oldStart
      let newNo = newStart
      const lines: DiffLine[] = []

      for (const rawLine of item['lines']) {
        if (typeof rawLine !== 'string') continue
        const prefix = rawLine[0]
        if (prefix === '+') {
          additions++
          lines.push({ kind: 'add', newNo: newNo !== undefined ? newNo++ : undefined, text: rawLine.slice(1) })
        } else if (prefix === '-') {
          deletions++
          lines.push({ kind: 'del', oldNo: oldNo !== undefined ? oldNo++ : undefined, text: rawLine.slice(1) })
        } else if (prefix === '\\') {
          lines.push({ kind: 'meta', text: rawLine })
        } else if (prefix === ' ' || rawLine === '') {
          lines.push({
            kind: 'ctx',
            oldNo: oldNo !== undefined ? oldNo++ : undefined,
            newNo: newNo !== undefined ? newNo++ : undefined,
            text: rawLine.slice(1),
          })
        } else {
          lines.push({
            kind: 'ctx',
            oldNo: oldNo !== undefined ? oldNo++ : undefined,
            newNo: newNo !== undefined ? newNo++ : undefined,
            text: rawLine,
          })
        }
      }

      const header = formatHunkHeader(oldStart, oldLines, newStart, newLines)
      if (lines.length > 0 || header !== '') hunks.push({ header, lines })
    }
  }

  if (hunks.length === 0) {
    if (!rawPath) return undefined
    if (typeof parsed['error'] === 'string' && parsed['error'].length > 0) return undefined
  }

  return {
    filePath: rawPath ? relativeToWorktree(rawPath, worktree) : undefined,
    rawPath,
    additions,
    deletions,
    hunks,
  }
}

export function parseCodexFileChanges(input: JsonValue | undefined, worktree?: string): CodexFileChange[] {
  if (!isRecord(input) || !Array.isArray(input['changes'])) return []
  const changes: CodexFileChange[] = []
  const seen = new Set<string>()
  for (const entry of input['changes']) {
    if (!isRecord(entry)) continue
    const rawPath = entry['path']
    if (typeof rawPath !== 'string' || !rawPath) continue
    const kind = entry['kind']
    const rawMovePath = isRecord(kind) && typeof kind['move_path'] === 'string' && kind['move_path']
      ? kind['move_path']
      : undefined
    const dedupeKey = rawPath + '\0' + (rawMovePath ?? '')
    if (seen.has(dedupeKey)) continue
    seen.add(dedupeKey)
    changes.push({
      path: relativeToWorktree(rawPath, worktree),
      rawPath,
      movePath: rawMovePath ? relativeToWorktree(rawMovePath, worktree) : undefined,
      rawMovePath,
    })
  }
  return changes
}
