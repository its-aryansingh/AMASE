export function agentLabel(harness: string, agent?: string) {
  if (harness === 'claude') return 'Claude Code'
  if (harness === 'codex') return 'Codex'
  if (harness === 'acp' && agent === 'gemini') return 'Gemini (ACP)'
  return agent ?? harness
}

