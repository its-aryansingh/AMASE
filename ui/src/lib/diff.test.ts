import assert from 'node:assert/strict'
import { test } from 'node:test'
import { parseDiff } from './diff.ts'

test('ignores empty or whitespace-only input', () => {
  assert.deepEqual(parseDiff(''), [])
  assert.deepEqual(parseDiff('\r\n  \n'), [])
})

test('parses a Git file header without hunks', () => {
  assert.deepEqual(parseDiff('diff --git a/script b/script\nold mode 100644\nnew mode 100755\n'), [{
    oldPath: 'script', newPath: 'script', status: 'modified', additions: 0, deletions: 0, hunks: [],
  }])
})

test('assigns context, deletion and addition numbers from independent hunk offsets', () => {
  const [file] = parseDiff([
    'diff --git a/example b/example', '--- a/example', '+++ b/example',
    '@@ -10,3 +22,4 @@ section', ' before', '---- removed', '++++ added', '+', ' after', '',
  ].join('\n'))
  assert.equal(file?.additions, 2)
  assert.equal(file?.deletions, 1)
  assert.deepEqual(file?.hunks, [{
    header: '@@ -10,3 +22,4 @@ section',
    lines: [
      { kind: 'ctx', oldNo: 10, newNo: 22, text: 'before' },
      { kind: 'del', oldNo: 11, text: '--- removed' },
      { kind: 'add', newNo: 23, text: '+++ added' },
      { kind: 'add', newNo: 24, text: '' },
      { kind: 'ctx', oldNo: 12, newNo: 25, text: 'after' },
    ],
  }])
})

test('parses added files with no old path or old line numbers', () => {
  const [file] = parseDiff([
    'diff --git a/new b/new', 'new file mode 100644', '--- /dev/null', '+++ b/new',
    '@@ -0,0 +1 @@', '+hello',
  ].join('\n'))
  assert.deepEqual(file, {
    oldPath: null, newPath: 'new', status: 'added', additions: 1, deletions: 0,
    hunks: [{ header: '@@ -0,0 +1 @@', lines: [{ kind: 'add', newNo: 1, text: 'hello' }] }],
  })
})

test('parses deleted files with no new path or new line numbers', () => {
  const [file] = parseDiff([
    'diff --git a/old b/old', 'deleted file mode 100644', '--- a/old', '+++ /dev/null',
    '@@ -1 +0,0 @@', '-goodbye',
  ].join('\n'))
  assert.deepEqual(file, {
    oldPath: 'old', newPath: null, status: 'deleted', additions: 0, deletions: 1,
    hunks: [{ header: '@@ -1 +0,0 @@', lines: [{ kind: 'del', oldNo: 1, text: 'goodbye' }] }],
  })
})

test('uses file modes to classify empty added and deleted files', () => {
  const files = parseDiff([
    'diff --git a/new b/new', 'new file mode 100644',
    'diff --git a/old b/old', 'deleted file mode 100644',
  ].join('\n'))
  assert.deepEqual(files.map(({ status, oldPath, newPath }) => [status, oldPath, newPath]), [
    ['added', null, 'new'], ['deleted', 'old', null],
  ])
})

test('uses rename metadata and preserves leading and trailing spaces', () => {
  const [file] = parseDiff([
    'diff --git a/ old name b/new name ', 'similarity index 100%',
    'rename from  old name', 'rename to new name ',
  ].join('\n'))
  assert.deepEqual(file, {
    oldPath: ' old name', newPath: 'new name ', status: 'renamed', additions: 0, deletions: 0, hunks: [],
  })
})

test('marks binary differences without inventing line counts', () => {
  const [file, added] = parseDiff([
    'diff --git a/logo.png b/logo.png', 'Binary files a/logo.png and b/logo.png differ',
    'diff --git a/icon.png b/icon.png', 'new file mode 100644', 'GIT binary patch', 'literal 12', '',
  ].join('\n'))
  assert.deepEqual(file, {
    oldPath: 'logo.png', newPath: 'logo.png', status: 'binary', additions: 0, deletions: 0, hunks: [],
  })
  assert.equal(added?.status, 'binary')
  assert.equal(added?.oldPath, null)
  assert.equal(added?.newPath, 'icon.png')
})

test('retains no-newline metadata without advancing line numbers', () => {
  const note = '\\ No newline at end of file'
  const [file] = parseDiff(['diff --git a/file b/file', '@@ -1 +1 @@', '-old', note, '+new', note].join('\n'))
  assert.deepEqual(file?.hunks[0]?.lines, [
    { kind: 'del', oldNo: 1, text: 'old' },
    { kind: 'meta', text: note },
    { kind: 'add', newNo: 1, text: 'new' },
    { kind: 'meta', text: note },
  ])
})

test('normalizes CRLF and preserves whitespace inside lines', () => {
  const [file] = parseDiff('diff --git a/f b/f\r\n@@ -1 +1 @@\r\n-\told  \r\n+\tnew  \r\n')
  assert.deepEqual(file?.hunks[0]?.lines.map(({ text }) => text), ['\told  ', '\tnew  '])
  assert.equal(file?.hunks[0]?.header, '@@ -1 +1 @@')
})

test('resets line numbers for each hunk', () => {
  const [file] = parseDiff(['diff --git a/f b/f', '@@ -2 +2 @@', '-a', '+b', '@@ -80 +85 @@', ' context'].join('\n'))
  assert.equal(file?.hunks.length, 2)
  assert.deepEqual(file?.hunks[1]?.lines[0], { kind: 'ctx', oldNo: 80, newNo: 85, text: 'context' })
})

test('starts a fresh record for each diff file', () => {
  const files = parseDiff([
    'diff --git a/first b/first', '@@ -1 +1 @@', '-a', '+b',
    'diff --git a/second b/second', '@@ -1 +1,2 @@', ' c', '+d',
  ].join('\n'))
  assert.deepEqual(files.map(({ newPath, additions, deletions }) => [newPath, additions, deletions]), [
    ['first', 1, 1], ['second', 1, 0],
  ])
})

test('reads quoted paths with spaces and Git C escapes', () => {
  const [file] = parseDiff([
    'diff --git "a/folder/my file \\"before\\"" "b/folder/my file \\303\\251\\t\\\\after"',
    'rename from "folder/my file \\"before\\""', 'rename to "folder/my file \\303\\251\\t\\\\after"',
    '--- "a/folder/my file \\"before\\""\t', '+++ "b/folder/my file \\303\\251\\t\\\\after"\t',
  ].join('\n'))
  assert.equal(file?.oldPath, 'folder/my file "before"')
  assert.equal(file?.newPath, 'folder/my file é\t\\after')
  assert.equal(file?.status, 'renamed')
})

test('splits unquoted paths with spaces and a literal side prefix', () => {
  const [file, text] = parseDiff([
    'diff --git a/dir b/file name b/dir b/file name',
    'Binary files a/dir b/file name and b/dir b/file name differ',
    'diff --git a/hello world b/hello world', '--- a/hello world\t', '+++ b/hello world\t',
  ].join('\n'))
  assert.equal(file?.oldPath, 'dir b/file name')
  assert.equal(file?.newPath, 'dir b/file name')
  assert.equal(text?.oldPath, 'hello world')
  assert.equal(text?.newPath, 'hello world')
})
