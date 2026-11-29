package waste

import (
	"slices"
	"strings"
)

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
	switch sub {
	case "apply", "checkout", "cherry-pick", "clean", "merge", "mv", "rebase", "reset",
		"restore", "revert", "rm", "stash", "switch":
	default:
		return false
	}

	required, optionalShort := gitValueOptions(sub)
	options := gitOptions(subArgs, required, optionalShort)
	if slices.Contains(options, "-h") || slices.Contains(options, "--help") {
		return false
	}
	switch sub {
	case "stash":
		return len(subArgs) == 0 || (subArgs[0] != "list" && subArgs[0] != "show")
	case "apply":
		return gitApplyWrites(options)
	case "clean", "mv", "rm":
		return !gitDryRun(options)
	default:
		return true
	}
}

// gitValueOptions lists the options whose operands could otherwise be mistaken
// for help or a mode flag. Optional short operands are attached to the flag.
func gitValueOptions(sub string) (required []string, optionalShort string) {
	switch sub {
	case "apply":
		return []string{"-p", "-C", "--exclude", "--include", "--whitespace", "--directory", "--build-fake-ancestor"}, ""
	case "clean":
		return []string{"-e", "--exclude"}, ""
	case "checkout":
		return []string{"-b", "-B", "--conflict", "--orphan", "--pathspec-from-file"}, "-t"
	case "cherry-pick", "revert":
		return []string{"--cleanup", "-m", "--mainline", "--strategy", "-X", "--strategy-option"}, "-S"
	case "merge":
		return []string{"--cleanup", "-s", "--strategy", "-X", "--strategy-option", "-m", "--message", "-F", "--file", "--into-name"}, "-S"
	case "rebase":
		return []string{"--onto", "-C", "--whitespace", "-x", "--exec", "-s", "--strategy", "-X", "--strategy-option"}, "-S"
	case "reset", "rm":
		return []string{"--pathspec-from-file"}, ""
	case "restore":
		return []string{"-s", "--source", "--conflict", "--pathspec-from-file"}, ""
	case "stash":
		return []string{"-m", "--message", "--pathspec-from-file"}, ""
	case "switch":
		return []string{"-c", "--create", "-C", "--force-create", "--conflict", "--orphan"}, "-t"
	default:
		return nil, ""
	}
}

func gitOptions(args []string, required []string, optionalShort string) []string {
	var options []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "--") {
			option, _, attached := strings.Cut(arg, "=")
			options = append(options, option)
			if !attached && slices.Contains(required, option) && i+1 < len(args) {
				i++
			}
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		for j := 1; j < len(arg); j++ {
			option := "-" + arg[j:j+1]
			options = append(options, option)
			if slices.Contains(required, option) {
				if j+1 == len(arg) && i+1 < len(args) {
					i++
				}
				break
			}
			if option == optionalShort {
				break
			}
		}
	}
	return options
}

func gitApplyWrites(options []string) bool {
	var check, stat, numstat, summary, apply, fakeAncestor bool
	for _, option := range options {
		switch option {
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
		case "--build-fake-ancestor":
			fakeAncestor = true
		case "--no-build-fake-ancestor":
			fakeAncestor = false
		}
	}
	return fakeAncestor || apply || (!check && !stat && !numstat && !summary)
}

func gitDryRun(options []string) bool {
	dryRun := false
	for _, option := range options {
		switch option {
		case "-n", "--dry-run":
			dryRun = true
		case "--no-dry-run":
			dryRun = false
		}
	}
	return dryRun
}
