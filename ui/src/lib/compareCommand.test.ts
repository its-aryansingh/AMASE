import assert from 'node:assert/strict'
import test from 'node:test'
import { commandPreview, isTestCommand } from './compareCommand.ts'

// Verbatim from a live codex-cli 0.172.0 run on Windows: a two-line script
// rendered as adjacent POSIX-quoted pieces inside powershell -Command.
const liveCodex = String.raw`"C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe" -Command '$env:GOCACHE=Join-Path $env:TEMP '"'calc-go-test-cache'` + '\n' + String.raw`go test ./calc"`

test('a live Codex PowerShell script previews its test line', () => {
  assert.equal(isTestCommand(liveCodex), true)
  assert.equal(commandPreview(liveCodex), 'go test ./calc')
})

test('adjacent quoted pieces join into one plain script', () => {
  const wrapped = String.raw`pwsh -NoProfile -Command 'echo it'"'"'s fine'`
  assert.equal(commandPreview(wrapped), "echo it's fine")
  assert.equal(isTestCommand(wrapped), false)
})

test('plain and Claude Bash commands pass through', () => {
  assert.equal(commandPreview('go test ./...'), 'go test ./...')
  assert.equal(commandPreview('ls -a; ls calc'), 'ls -a; ls calc')
  assert.equal(isTestCommand('go testdata/run.sh'), false)
})

test('a script without a test run previews its first line', () => {
  const script = String.raw`powershell.exe -Command 'git status --short` + '\n' + String.raw`git diff'`
  assert.equal(commandPreview(script), 'git status --short')
})
