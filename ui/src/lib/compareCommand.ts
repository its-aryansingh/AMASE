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
  if (!script) return command
  if (script.startsWith('"') && script.endsWith('"')) return script.slice(1, -1)
  if (script.startsWith("'") && script.endsWith("'")) return script.slice(1, -1).replace(/'\\''|'"'"'/g, "'")
  return script
}

export function isTestCommand(command: string) {
  return testRunner.test(unwrapWindowsCommand(command.trim()).replace(posixShell, ''))
}

export function commandPreview(command: string) {
  return unwrapWindowsCommand(command.trim()).trim().split(/\r?\n/, 1)[0] ?? ''
}
