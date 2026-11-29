export type DiffStatus = 'added' | 'deleted' | 'modified' | 'renamed' | 'binary'

export interface DiffLine {
  kind: 'add' | 'del' | 'ctx' | 'meta'
  oldNo?: number
  newNo?: number
  text: string
}

export interface DiffHunk {
  header: string
  lines: DiffLine[]
}

export interface DiffFile {
  oldPath: string | null
  newPath: string | null
  status: DiffStatus
  additions: number
  deletions: number
  hunks: DiffHunk[]
}

const quotedPath = String.raw`"(?:[^"\\]|\\.)*"`
const gitPaths = new RegExp(`^(${quotedPath}|a/.*?) (${quotedPath}|b/.*)$`)
const pathMarker = new RegExp(`^(${quotedPath}|[^\\t]*)`)
const hunkRange = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/
const decoder = new TextDecoder('utf-8', { ignoreBOM: true })
const escapes = new Map([
  ['a', '\x07'], ['b', '\b'], ['t', '\t'], ['n', '\n'], ['v', '\v'],
  ['f', '\f'], ['r', '\r'], ['"', '"'], ['\\', '\\'],
])

function unquotePath(path: string): string {
  if (!path.startsWith('"') || !path.endsWith('"')) return path
  return path.slice(1, -1).replace(/(?:\\[0-7]{3})+|\\(.)/g, (token: string, escape: string | undefined) => {
    if (escape !== undefined) return escapes.get(escape) ?? escape
    const bytes = token.split('\\').slice(1).map((octal) => Number.parseInt(octal, 8))
    return decoder.decode(Uint8Array.from(bytes))
  })
}

function prefixedPath(path: string, side: 'a/' | 'b/'): string | null {
  const decoded = unquotePath(path)
  if (decoded === '/dev/null' || !decoded) return null
  return decoded.startsWith(side) ? decoded.slice(2) : decoded
}

function startFile(header: string): DiffFile {
  // Git leaves spaces unquoted. Identical paths determine the split even if a path contains " b/".
  const middle = (header.length - 1) / 2
  const samePath = header.startsWith('a/') && header.startsWith(' b/', middle)
    && Number.isInteger(middle) && header.slice(2, middle) === header.slice(middle + 3)
  const [, oldPath = '', newPath = ''] = samePath
    ? [header, header.slice(0, middle), header.slice(middle + 1)]
    : gitPaths.exec(header) ?? []
  return {
    oldPath: prefixedPath(oldPath, 'a/'), newPath: prefixedPath(newPath, 'b/'),
    status: 'modified', additions: 0, deletions: 0, hunks: [],
  }
}

function readFileHeader(file: DiffFile, line: string) {
  if (line.startsWith('new file mode ')) {
    file.status = 'added'
    file.oldPath = null
  } else if (line.startsWith('deleted file mode ')) {
    file.status = 'deleted'
    file.newPath = null
  } else if (line.startsWith('rename from ')) {
    file.status = 'renamed'
    file.oldPath = unquotePath(line.slice('rename from '.length))
  } else if (line.startsWith('rename to ')) {
    file.status = 'renamed'
    file.newPath = unquotePath(line.slice('rename to '.length))
  } else if (line.startsWith('--- ')) {
    file.oldPath = prefixedPath(pathMarker.exec(line.slice(4))?.[1] ?? '', 'a/')
    if (file.oldPath === null) file.status = 'added'
  } else if (line.startsWith('+++ ')) {
    file.newPath = prefixedPath(pathMarker.exec(line.slice(4))?.[1] ?? '', 'b/')
    if (file.newPath === null) file.status = 'deleted'
  } else if (/^Binary files .* differ$/.test(line) || line === 'GIT binary patch') {
    file.status = 'binary'
  }
}

export function parseDiff(diff: string): DiffFile[] {
  const files: DiffFile[] = []
  let file: DiffFile | undefined
  let hunk: DiffHunk | undefined
  let oldNo = 0
  let newNo = 0

  for (const line of diff.split(/\r?\n/)) {
    if (line.startsWith('diff --git ')) {
      file = startFile(line.slice('diff --git '.length))
      files.push(file)
      hunk = undefined
      continue
    }
    if (!file) continue

    const range = hunkRange.exec(line)
    if (range) {
      hunk = { header: line, lines: [] }
      file.hunks.push(hunk)
      oldNo = Number(range[1])
      newNo = Number(range[2])
      continue
    }
    if (!hunk) {
      readFileHeader(file, line)
      continue
    }

    const content = line.slice(1)
    switch (line[0]) {
      case '+':
        hunk.lines.push({ kind: 'add', newNo: newNo++, text: content })
        file.additions++
        break
      case '-':
        hunk.lines.push({ kind: 'del', oldNo: oldNo++, text: content })
        file.deletions++
        break
      case ' ':
        hunk.lines.push({ kind: 'ctx', oldNo: oldNo++, newNo: newNo++, text: content })
        break
      case '\\':
        hunk.lines.push({ kind: 'meta', text: line })
        break
    }
  }

  return files
}
