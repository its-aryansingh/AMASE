import { readdir, readFile } from 'node:fs/promises'
import { dirname, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const uiRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const distHtml = resolve(uiRoot, '../amase/web/dist/index.html')
const srcDir = resolve(uiRoot, 'src')

const forbiddenPatterns = [
  { label: 'innerHTML', pattern: /\binnerHTML\b/ },
  { label: "setAttribute('style', ...)", pattern: /\bsetAttribute\s*\(\s*['"`]style['"`]/ },
  { label: 'dangerouslySetInnerHTML', pattern: /\bdangerouslySetInnerHTML\b/ },
  { label: 'eval(', pattern: /\beval\s*\(/ },
  { label: 'new Function(', pattern: /\bnew\s+Function\s*\(/ },
]

async function collectFiles(dir) {
  const entries = await readdir(dir, { withFileTypes: true })
  const files = []
  for (const entry of entries) {
    const full = resolve(dir, entry.name)
    if (entry.isDirectory()) {
      files.push(...await collectFiles(full))
    } else if (entry.isFile()) {
      files.push(full)
    }
  }
  return files
}

const errors = []

let html = ''
try {
  html = await readFile(distHtml, 'utf8')
} catch (error) {
  errors.push(`missing built index.html at ${distHtml}: ${error instanceof Error ? error.message : String(error)}`)
}

if (html) {
  for (const match of html.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/gi)) {
    if (match[1] && match[1].trim().length > 0) {
      errors.push('amase/web/dist/index.html contains an inline <script> body')
    }
  }
  if (/<style\b/i.test(html)) {
    errors.push('amase/web/dist/index.html contains a <style> tag')
  }
}

const sourceFiles = await collectFiles(srcDir)
for (const file of sourceFiles) {
  const content = await readFile(file, 'utf8')
  const lines = content.split(/\r?\n/)
  for (let index = 0; index < lines.length; index++) {
    const line = lines[index]
    for (const rule of forbiddenPatterns) {
      if (rule.pattern.test(line)) {
        errors.push(`${relative(uiRoot, file)}:${index + 1} contains forbidden ${rule.label}`)
      }
    }
  }
}

if (errors.length > 0) {
  for (const message of errors) console.error('CSP check failed:', message)
  process.exit(1)
}

console.log(`CSP check passed (${sourceFiles.length} source files + dist/index.html clean)`)
