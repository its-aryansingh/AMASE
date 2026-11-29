package waste

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/its-aryansingh/toolgate/guard"
)

func inspectShell(source string) (test, mutation bool) {
	script := guard.ParseShell(source)
	// A trailing command, pipeline, or background job can mask a test's
	// status. Only use simple foreground tests, optionally after setup.
	test = !script.Partial && len(script.Commands) > 0
	// ParseShell flattens conditional separators. A successful OR-list could
	// skip the test, so require unambiguous setup for multi-command inputs.
	if len(script.Commands) > 1 && strings.Contains(source, "||") {
		test = false
	}
	for i, command := range script.Commands {
		name, args := executable(command)
		mutation = mutation || shellWrites(name, args, command)
		if command.Background || command.Nested || command.Depth > 0 || command.PipeFrom || command.PipeTo {
			test = false
		}
		if i == len(script.Commands)-1 {
			test = test && isTestCommand(name, args)
		} else {
			test = test && (name == "cd" || name == "export" ||
				(len(command.Words) == 0 && len(command.Assignments) > 0))
		}
	}
	return test, mutation
}

func executable(command guard.Command) (string, []string) {
	if !command.Resolvable() {
		return "", nil
	}
	name, args := command.Base(), command.Args()
	// Unwrap common launchers without interpreting shell expansion.
	for name == "env" || name == "command" || name == "npx" || name == "uv" {
		switch name {
		case "env":
			for len(args) > 0 && strings.Contains(args[0], "=") && !strings.HasPrefix(args[0], "-") {
				args = args[1:]
			}
		case "uv":
			if len(args) == 0 || args[0] != "run" {
				return name, args
			}
			args = args[1:]
		}
		if len(args) > 0 && (args[0] == "--" || (name == "npx" && args[0] == "--no-install")) {
			args = args[1:]
		}
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			return "", nil
		}
		name, args = args[0], args[1:]
	}
	return strings.TrimSuffix(path.Base(name), ".exe"), args
}

func isTestCommand(name string, args []string) bool {
	if name == "go" {
		return isGoTest(args)
	}
	for _, arg := range args {
		switch arg {
		case "--help", "-h", "--version", "--collect-only", "--collectonly", "--listTests", "--no-run", "--dry-run":
			return false
		}
	}
	switch name {
	case "pytest", "jest":
		return true
	case "vitest":
		return len(args) == 0 || args[0] != "list"
	case "python", "python3", "py":
		return len(args) >= 2 && args[0] == "-m" && args[1] == "pytest"
	case "npm", "pnpm", "yarn", "cargo", "mvn", "mvnw", "gradle", "gradlew", "make", "dotnet":
		return len(args) > 0 && (args[0] == "test" ||
			((name == "npm" || name == "pnpm" || name == "yarn") &&
				len(args) > 1 && (args[0] == "run" || args[0] == "run-script") && args[1] == "test"))
	default:
		return false
	}
}

var goBuildValueFlags = map[string]bool{
	"-C": true, "-asmflags": true, "-buildmode": true, "-buildvcs": true, "-compiler": true,
	"-covermode": true, "-coverpkg": true, "-exec": true, "-gccgoflags": true, "-gcflags": true,
	"-installsuffix": true, "-ldflags": true, "-mod": true, "-modfile": true, "-o": true,
	"-overlay": true, "-p": true, "-pgo": true, "-pkgdir": true, "-tags": true, "-toolexec": true,
}

var goTestBinaryValueFlags = map[string]bool{
	"bench": true, "benchtime": true, "blockprofile": true, "blockprofilerate": true,
	"count": true, "coverprofile": true, "cpu": true, "cpuprofile": true, "fuzz": true,
	"fuzzminimizetime": true, "fuzztime": true, "list": true, "memprofile": true,
	"memprofilerate": true, "mutexprofile": true, "mutexprofilefraction": true,
	"outputdir": true, "parallel": true, "run": true, "shuffle": true, "skip": true,
	"timeout": true, "trace": true, "vet": true,
}

func isGoTest(args []string) bool {
	if len(args) == 0 || args[0] != "test" {
		return false
	}
	var compileOnly, dryRun bool
	var listPattern string
	inTestBinaryArgs := false
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if !inTestBinaryArgs {
			if arg == "--" {
				break
			}
			if arg == "-args" {
				inTestBinaryArgs = true
				continue
			}
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			continue
		}
		name, val, hasEq := strings.Cut(arg, "=")
		name = normalizeGoFlag(name)
		if inTestBinaryArgs {
			if name == "-test.list" {
				v, ok := nextGoFlagValue(args, &i, val, hasEq)
				if !ok {
					return false
				}
				listPattern = v
			}
			continue
		}
		switch name {
		case "-h", "-help", "-version":
			return false
		case "-c":
			b, ok := parseGoBoolFlag(val, hasEq)
			if !ok {
				return false
			}
			compileOnly = b
		case "-n":
			b, ok := parseGoBoolFlag(val, hasEq)
			if !ok {
				return false
			}
			dryRun = b
		case "-list", "-test.list":
			v, ok := nextGoFlagValue(args, &i, val, hasEq)
			if !ok {
				return false
			}
			listPattern = v
		default:
			if !hasEq && takesGoValue(name) && i+1 < len(args) {
				i++
			}
		}
	}
	return !compileOnly && !dryRun && listPattern == ""
}

func normalizeGoFlag(flag string) string {
	if strings.HasPrefix(flag, "--") {
		return flag[1:]
	}
	return flag
}

func parseGoBoolFlag(val string, hasEq bool) (bool, bool) {
	if !hasEq {
		return true, true
	}
	b, err := strconv.ParseBool(val)
	return b, err == nil
}

func nextGoFlagValue(args []string, i *int, val string, hasEq bool) (string, bool) {
	if hasEq {
		return val, true
	}
	if *i+1 >= len(args) {
		return "", false
	}
	*i++
	return args[*i], true
}

func takesGoValue(name string) bool {
	if goBuildValueFlags[name] {
		return true
	}
	trimmed := strings.TrimPrefix(strings.TrimPrefix(name, "-test."), "-")
	return goTestBinaryValueFlags[trimmed]
}

func shellWrites(name string, args []string, command guard.Command) bool {
	for _, redirect := range command.Redirects {
		if redirect.Writes() && redirect.Target.Literal != "/dev/null" && redirect.Target.Literal != "NUL" {
			return true
		}
	}
	switch name {
	case "apply_patch", "cp", "mv", "rm", "rmdir", "mkdir", "touch", "install", "ln", "truncate",
		"chmod", "chown", "patch", "tee", "Set-Content", "Add-Content", "Remove-Item", "Move-Item",
		"Copy-Item", "New-Item", "Out-File":
		return true
	case "sed":
		for _, arg := range args {
			if strings.HasPrefix(arg, "-i") || strings.HasPrefix(arg, "--in-place") {
				return true
			}
		}
	case "gofmt":
		return command.HasFlag("-w")
	case "go":
		return len(args) > 0 && args[0] == "fmt"
	case "prettier":
		return slices.Contains(args, "--write")
	case "git":
		return gitWrites(args)
	}
	return false
}

func gitSubcommand(args []string) (string, []string) {
	for len(args) > 0 {
		word := args[0]
		if !strings.HasPrefix(word, "-") {
			return word, args[1:]
		}
		args = args[1:]
		option, _, attached := strings.Cut(word, "=")
		switch option {
		case "-C", "-c":
			if attached || len(args) == 0 {
				return "", nil
			}
			args = args[1:]
		case "--git-dir", "--work-tree", "--namespace", "--config-env", "--super-prefix", "--attr-source":
			if !attached {
				if len(args) == 0 {
					return "", nil
				}
				args = args[1:]
			}
		case "--exec-path":
			if !attached {
				return "", nil
			}
		case "-p", "-P", "--paginate", "--no-pager", "--bare", "--no-replace-objects", "--no-lazy-fetch",
			"--no-optional-locks", "--no-advice", "--literal-pathspecs", "--no-literal-pathspecs",
			"--glob-pathspecs", "--noglob-pathspecs", "--icase-pathspecs":
			if attached {
				return "", nil
			}
		default:
			return "", nil
		}
	}
	return "", nil
}

func gitWrites(args []string) bool {
	sub, subArgs := gitSubcommand(args)
	if !slices.Contains([]string{
		"apply", "checkout", "cherry-pick", "clean", "merge", "mv", "rebase", "reset",
		"restore", "revert", "rm", "stash", "switch",
	}, sub) {
		return false
	}
	for _, arg := range subArgs {
		if arg == "--" {
			break
		}
		if arg == "-h" || arg == "--help" {
			return false
		}
	}
	switch sub {
	case "stash":
		return len(subArgs) == 0 || (subArgs[0] != "list" && subArgs[0] != "show")
	case "apply":
		return gitApplyWrites(subArgs)
	case "clean":
		return !gitDryRun(subArgs, map[string]bool{"-e": true, "--exclude": true}, "-e")
	case "mv":
		return !gitDryRun(subArgs, nil, "")
	case "rm":
		return !gitDryRun(subArgs, map[string]bool{"--pathspec-from-file": true}, "")
	default:
		return true
	}
}

func gitApplyWrites(subArgs []string) bool {
	var check, stat, numstat, summary, apply bool
	for i := 0; i < len(subArgs); i++ {
		arg := subArgs[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		opt, _, attached := strings.Cut(arg, "=")
		switch opt {
		case "--check":
			check = true
		case "--no-check":
			check = false
		case "--stat":
			stat = true
		case "--no-stat":
			stat = false
		case "--numstat":
			numstat = true
		case "--no-numstat":
			numstat = false
		case "--summary":
			summary = true
		case "--no-summary":
			summary = false
		case "--apply":
			apply = true
		case "--no-apply":
			apply = false
		case "-p", "-C", "--exclude", "--include", "--whitespace", "--directory", "--build-fake-ancestor":
			if !attached && i+1 < len(subArgs) {
				i++
			}
		}
	}
	return apply || (!check && !stat && !numstat && !summary)
}

func gitDryRun(subArgs []string, valueFlags map[string]bool, attachedValuePrefix string) bool {
	dryRun := false
	for i := 0; i < len(subArgs); i++ {
		arg := subArgs[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		if arg == "--dry-run" {
			dryRun = true
			continue
		}
		if arg == "--no-dry-run" {
			dryRun = false
			continue
		}
		opt, _, attached := strings.Cut(arg, "=")
		if valueFlags[opt] {
			if !attached && i+1 < len(subArgs) {
				i++
			}
			continue
		}
		if attachedValuePrefix != "" && strings.HasPrefix(arg, attachedValuePrefix) {
			continue
		}
		if !strings.HasPrefix(arg, "--") && strings.ContainsRune(arg[1:], 'n') {
			dryRun = true
		}
	}
	return dryRun
}

var bashExitLine = regexp.MustCompile(`(?im)^\s*(?:command\s+)?(?:exit(?:ed with)?(?:\s+exit)?\s+code|exit status)\s*:?\s*([0-9]+)\b`)

type testOutcome uint8

const (
	testUnknown testOutcome = iota
	testPassed
	testFailed
)

type bashStatus struct {
	Outcome  testOutcome
	State    string
	ExitCode int
}

func bashCompletion(content, metadata json.RawMessage, toolError *bool) bashStatus {
	var details struct {
		Interrupted      bool   `json:"interrupted"`
		ExitCode         *int   `json:"exitCode"`
		BackgroundTaskID string `json:"backgroundTaskId"`
	}
	isError := toolError != nil && *toolError
	if json.Unmarshal(metadata, &details) == nil {
		if details.Interrupted {
			return bashStatus{Outcome: testUnknown, State: "interrupted"}
		}
		if details.BackgroundTaskID != "" {
			return bashStatus{Outcome: testUnknown, State: "background"}
		}
		if details.ExitCode != nil {
			if isError || *details.ExitCode != 0 {
				return bashStatus{Outcome: testFailed, State: "failed", ExitCode: *details.ExitCode}
			}
			return bashStatus{Outcome: testPassed, State: "passed"}
		}
	}
	if isError || bashFailure(content) {
		return bashStatus{Outcome: testFailed, State: "failed"}
	}
	if toolError != nil || (len(content) > 0 && string(content) != "null") {
		return bashStatus{Outcome: testPassed, State: "passed"}
	}
	return bashStatus{Outcome: testUnknown, State: "unknown"}
}

// Only inspect Bash output for an explicit nonzero status. Tool error
// accounting uses the structured is_error flag independently of this hint.
func bashFailure(raw json.RawMessage) bool {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return nonzeroExit(text)
	}
	var blocks []struct {
		Kind string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		for _, block := range blocks {
			if block.Kind == "text" && nonzeroExit(block.Text) {
				return true
			}
		}
	}
	return false
}

func nonzeroExit(text string) bool {
	for _, match := range bashExitLine.FindAllStringSubmatch(text, -1) {
		if strings.TrimLeft(match[1], "0") != "" {
			return true
		}
	}
	return false
}
