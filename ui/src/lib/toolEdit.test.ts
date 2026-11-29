import assert from 'node:assert/strict'
import { test } from 'node:test'
import { isClaudeEditTool, isCodexFileChangeTool, parseClaudeEditResult, parseCodexFileChanges, relativeToWorktree } from './toolEdit.ts'

test('identifies Claude edit tools and Codex fileChange tools', () => {
  for (const name of ['Edit', 'Write', 'MultiEdit', 'NotebookEdit']) {
    assert.equal(isClaudeEditTool(name), true)
  }
  assert.equal(isClaudeEditTool('Bash'), false)
  assert.equal(isClaudeEditTool('Read'), false)
  assert.equal(isCodexFileChangeTool('fileChange'), true)
  assert.equal(isCodexFileChangeTool('fileChange.grantRoot'), true)
  assert.equal(isCodexFileChangeTool('commandExecution'), false)
})

test('parses full Claude Edit JSON with structuredPatch and relativizes inside worktree', () => {
  const worktree = '/workspace/amase-demo/.amase/worktrees/tsk_1'
  const raw = JSON.stringify({
    filePath: `${worktree}/calc/calc.go`,
    oldString: 'return a - b',
    newString: 'return a + b',
    structuredPatch: [
      {
        oldStart: 4,
        oldLines: 3,
        newStart: 4,
        newLines: 4,
        lines: [
          ' func Add(a, b int) int {',
          '-return a - b',
          '+// fixed operator',
          '+return a + b',
          ' }',
        ],
      },
      {
        oldStart: 20,
        oldLines: 1,
        newStart: 21,
        newLines: 1,
        lines: ['-oldTail', '+newTail', '\\ No newline at end of file'],
      },
    ],
  })

  const parsed = parseClaudeEditResult(raw, worktree)
  assert.ok(parsed)
  assert.equal(parsed.filePath, 'calc/calc.go')
  assert.equal(parsed.rawPath, `${worktree}/calc/calc.go`)
  assert.equal(parsed.additions, 3)
  assert.equal(parsed.deletions, 2)
  assert.equal(parsed.hunks.length, 2)
  assert.equal(parsed.hunks[0]?.header, '@@ -4,3 +4,4 @@')
  assert.deepEqual(parsed.hunks[0]?.lines, [
    { kind: 'ctx', oldNo: 4, newNo: 4, text: 'func Add(a, b int) int {' },
    { kind: 'del', oldNo: 5, text: 'return a - b' },
    { kind: 'add', newNo: 5, text: '// fixed operator' },
    { kind: 'add', newNo: 6, text: 'return a + b' },
    { kind: 'ctx', oldNo: 6, newNo: 7, text: '}' },
  ])
  assert.deepEqual(parsed.hunks[1]?.lines[2], { kind: 'meta', text: '\\ No newline at end of file' })
})

test('returns undefined on truncated or unparsable output_prefix without throwing', () => {
  const truncated = '{"filePath":"/wt/big.ts","oldString":"a","structuredPatch":[{"oldStart":1,"lines":["-a",'
  assert.equal(parseClaudeEditResult(truncated, '/wt'), undefined)
  assert.equal(parseClaudeEditResult('Updated calc/calc.go', '/wt'), undefined)
  assert.equal(parseClaudeEditResult('', '/wt'), undefined)
  assert.equal(parseClaudeEditResult('[1,2,3]', '/wt'), undefined)
  assert.equal(parseClaudeEditResult('{"status":"ok"}', '/wt'), undefined)
  assert.equal(parseClaudeEditResult('{"notebook_path":"/wt/nb.ipynb","error":"Cell not found"}', '/wt'), undefined)
})

test('handles valid Claude Write or NotebookEdit JSON with no structuredPatch', () => {
  const writeCreate = JSON.stringify({
    type: 'create',
    filePath: '/wt/calc/notes.md',
    content: '# Notes\n',
    structuredPatch: [],
  })
  const parsedWrite = parseClaudeEditResult(writeCreate, '/wt')
  assert.deepEqual(parsedWrite, {
    filePath: 'calc/notes.md',
    rawPath: '/wt/calc/notes.md',
    additions: 0,
    deletions: 0,
    hunks: [],
  })

  const notebookEdit = JSON.stringify({
    notebook_path: '/wt/notebooks/eval.ipynb',
    new_source: 'print(42)',
    edit_mode: 'replace',
  })
  const parsedNotebook = parseClaudeEditResult(notebookEdit, '/wt')
  assert.deepEqual(parsedNotebook, {
    filePath: 'notebooks/eval.ipynb',
    rawPath: '/wt/notebooks/eval.ipynb',
    additions: 0,
    deletions: 0,
    hunks: [],
  })
})

test('relativizes Windows paths cleanly and preserves paths outside the worktree', () => {
  const worktree = 'C:\\Users\\user\\amase-wt\\AGY-polish'
  const inside = 'C:\\Users\\user\\amase-wt\\AGY-polish\\ui\\src\\App.tsx'
  const mixedCase = 'c:/users/user/amase-wt/agy-polish/ui/src/main.tsx'
  const sibling = 'C:\\Users\\user\\amase-wt\\AGY-polish-2\\ui\\src\\App.tsx'
  const otherDrive = 'D:\\external\\secret.txt'

  assert.equal(relativeToWorktree(inside, worktree + '\\'), 'ui/src/App.tsx')
  assert.equal(relativeToWorktree(mixedCase, worktree), 'ui/src/main.tsx')
  assert.equal(relativeToWorktree(sibling, worktree), sibling)
  assert.equal(relativeToWorktree(otherDrive, worktree), otherDrive)

  const winJson = JSON.stringify({
    filePath: inside,
    structuredPatch: [{ oldStart: 1, oldLines: 1, newStart: 1, newLines: 1, lines: ['-a', '+b'] }],
  })
  const parsed = parseClaudeEditResult(winJson, worktree)
  assert.equal(parsed?.filePath, 'ui/src/App.tsx')
  assert.equal(parsed?.additions, 1)
  assert.equal(parsed?.deletions, 1)

  // POSIX paths remain case-sensitive.
  assert.equal(relativeToWorktree('/Work/Repo/file.ts', '/work/repo'), '/Work/Repo/file.ts')
})

test('parses Codex fileChange input.changes[].path and move_path safely', () => {
  const worktree = 'C:\\Users\\user\\amase-wt\\AGY-polish'
  const changes = parseCodexFileChanges({
    id: 'change-1',
    type: 'fileChange',
    changes: [
      { path: `${worktree}\\ui\\src\\App.tsx`, kind: { type: 'update' } },
      { path: `${worktree}\\old.txt`, kind: { move_path: `${worktree}\\new.txt` } },
      { path: `${worktree}\\ui\\src\\App.tsx`, kind: { type: 'update' } },
      { path: 'D:\\outside\\other.txt' },
      { path: '' },
    ],
  }, worktree)

  assert.deepEqual(changes, [
    { path: 'ui/src/App.tsx', rawPath: `${worktree}\\ui\\src\\App.tsx`, movePath: undefined, rawMovePath: undefined },
    { path: 'old.txt', rawPath: `${worktree}\\old.txt`, movePath: 'new.txt', rawMovePath: `${worktree}\\new.txt` },
    { path: 'D:\\outside\\other.txt', rawPath: 'D:\\outside\\other.txt', movePath: undefined, rawMovePath: undefined },
  ])

  assert.deepEqual(parseCodexFileChanges({ bytes: 50000, sha256: 'abc', prefix: '{"changes":[' }, worktree), [])
  assert.deepEqual(parseCodexFileChanges(undefined, worktree), [])
})
