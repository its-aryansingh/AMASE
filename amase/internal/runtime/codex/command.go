package codex

import (
	"path"
	"strings"

	"github.com/its-aryansingh/amase/internal/policy"
)

// approvalCommand converts app-server's shlex_join rendering of execution
// argv into the command text accepted by AMASE's POSIX policy.
func approvalCommand(rendered string) (string, bool) {
	argv, ok := splitCommandArgv(rendered)
	if !ok || len(argv) == 0 || argv[0] == "" {
		return rendered, false
	}
	base := strings.TrimSuffix(strings.ToLower(path.Base(strings.ReplaceAll(argv[0], `\`, "/"))), ".exe")
	switch base {
	case "bash", "sh", "zsh", "dash":
		// Extra options or positional arguments change how the script runs.
		if len(argv) != 3 || (argv[1] != "-c" && argv[1] != "-lc") || strings.TrimSpace(argv[2]) == "" {
			return rendered, false
		}
	case "cmd", "powershell", "pwsh", "fish", "csh", "tcsh", "ksh", "mksh", "ash", "nu", "xonsh", "elvish":
		return rendered, false
	}
	command, dialect := policy.UnwrapArgv(argv)
	return command, dialect == "posix"
}

// splitCommandArgv parses literal shlex words. Operators and expansions in the
// outer rendering are invalid. A wrapped shell script is one quoted word.
func splitCommandArgv(rendered string) ([]string, bool) {
	var argv []string
	var word strings.Builder
	var quote byte
	started := false
	for i := 0; i < len(rendered); i++ {
		ch := rendered[i]
		if ch == 0 {
			return nil, false
		}
		switch {
		case quote != 0 && ch == quote:
			quote = 0
		case quote == '\'':
			word.WriteByte(ch)
		case ch == '\\':
			if i+1 == len(rendered) || strings.ContainsRune("\x00\r\n", rune(rendered[i+1])) {
				return nil, false
			}
			if quote == 0 || strings.ContainsRune("\\\"$`", rune(rendered[i+1])) {
				i++
				ch = rendered[i]
			}
			word.WriteByte(ch)
			started = true
		case quote == '"':
			if ch == '$' || ch == '`' {
				return nil, false
			}
			word.WriteByte(ch)
		case ch == '\'' || ch == '"':
			quote, started = ch, true
		case ch == ' ' || ch == '\t':
			if started {
				argv = append(argv, word.String())
				word.Reset()
				started = false
			}
		case ch < ' ' || strings.ContainsRune("$`|&;<>()*?[]{}~#!", rune(ch)):
			return nil, false
		default:
			word.WriteByte(ch)
			started = true
		}
	}
	if started {
		argv = append(argv, word.String())
	}
	return argv, quote == 0
}
