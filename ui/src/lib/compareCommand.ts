const testRunner = /(?:^|&&|\|\||[;\n])\s*(?:go\s+test|pytest|(?:npm|pnpm|yarn)\s+(?:run\s+)?test|vitest|jest|cargo\s+test|mvn\s+test|(?:\.\/)?gradlew?\s+test)(?=$|[\s;&|"'])/
const posixShell = /^(?:\/bin\/)?(?:ba)?sh\s+.*?-l?c\s+["']?/i

function unwrapWindowsCommand(command: string) {
  const [, quoted, bare, args] = /^(?:"([^"\r\n]+)"|([^\s"']+))\s+([\s\S]+)$/.exec(command) ?? []
  const executable = (quoted ?? bare)?.split(/[\\/]/).at(-1)
  if (!executable || !args) return command

  const script = /^(?:powershell|pwsh)(?:\.exe)?$/i.test(executable)
    ? /^(?:(?:-[\w-]+|\w[\w.-]*)\s+)*?-Command\s+([\s\S]+)$/i.exec(args)?.[1]
    : /^cmd(?:\.exe)?$/i.test(executable)
      ? /^(?:\/[a-z]+\s+)*?\/c\s+([\s\S]+)$/i.exec(args)?.[1]
      : undefined
  return script ? shellWords(script) : command
}

// Codex renders argv with POSIX quoting, so one argument can be several
// adjacent quoted pieces ('a '"'b'"); join the words back into plain text.
function shellWords(text: string) {
  const words: string[] = []
  let word = ''
  let started = false
  for (let i = 0; i < text.length; i++) {
    const ch = text.charAt(i)
    if (ch === "'") {
      const end = text.indexOf("'", i + 1)
      if (end < 0) return text
      word += text.slice(i + 1, end)
      i = end
      started = true
    } else if (ch === '"') {
      let j = i + 1
      for (; j < text.length && text.charAt(j) !== '"'; j++) {
        if (text.charAt(j) === '\\' && j + 1 < text.length && '"\\$`'.includes(text.charAt(j + 1))) j++
        word += text.charAt(j)
      }
      if (j >= text.length) return text
      i = j
      started = true
    } else if (ch === ' ' || ch === '\t') {
      if (started) words.push(word)
      word = ''
      started = false
    } else {
      word += ch === '\\' && i + 1 < text.length ? text.charAt(++i) : ch
      started = true
    }
  }
  if (started) words.push(word)
  return words.join(' ')
}

export function isTestCommand(command: string) {
  return testRunner.test(unwrapWindowsCommand(command.trim()).replace(posixShell, ''))
}

// The preview names the test run when the script contains one, not whatever
// setup line (such as an environment variable) happens to come first.
export function commandPreview(command: string) {
  const lines = unwrapWindowsCommand(command.trim()).trim().split(/\r?\n/).map((line) => line.trim()).filter(Boolean)
  return lines.find((line) => testRunner.test(line)) ?? lines[0] ?? ''
}
