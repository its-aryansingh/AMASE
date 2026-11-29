package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/its-aryansingh/amase/internal/api"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/runtime/claude"
	"github.com/its-aryansingh/amase/internal/runtime/codex"
)

type harnessProbe func(api.Harness, runtime.Adapter) (version, reason string)

func harnessCatalog(adapters map[runtime.Harness]runtime.Adapter, probe harnessProbe) []api.Harness {
	entries := []api.Harness{
		{ID: "claude", Label: "Claude Code"},
		{ID: "codex", Label: "Codex"},
		{ID: "acp", Agent: "gemini", Label: "Gemini (ACP)"},
	}
	var probes sync.WaitGroup
	for i, entry := range entries {
		adapter := adapters[runtime.Harness(entry.ID)]
		if adapter == nil {
			entries[i].Reason = "Not available in this build"
			continue
		}
		probes.Add(1)
		go func() {
			defer probes.Done()
			entry.Version, entry.Reason = probe(entry, adapter)
			entry.Available = entry.Reason == ""
			entries[i] = entry
		}()
	}
	probes.Wait()
	return entries
}

func probeHarness(entry api.Harness, adapter runtime.Adapter) (string, string) {
	name := entry.ID
	if entry.Agent != "" {
		name = entry.Agent
	}
	executable := name
	switch a := adapter.(type) {
	case *claude.Adapter:
		if a.Executable != "" {
			executable = a.Executable
		}
	case *codex.Adapter:
		if a.Executable != "" {
			executable = a.Executable
		}
	}
	return probeHarnessVersion(context.Background(), entry.ID, name, executable, exec.LookPath, runCLI)
}

func probeHarnessVersion(ctx context.Context, harness, name, executable string, look cliLookup, run cliRunner) (string, string) {
	path, err := look(executable)
	if err != nil {
		return "", name + " executable was not found on PATH"
	}
	path, prefix, ok := harnessVersionLauncher(harness, path, look)
	if !ok {
		return "", name + " launcher could not be resolved"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	stdout, stderr, err := run(ctx, path, append(prefix, "--version")...)
	version := firstCLILine(stdout, 200)
	if version == "" {
		version = firstCLILine(stderr, 200)
	}
	if err != nil || version == "" {
		return "", name + " --version did not return a version"
	}
	return version, ""
}

// The runtime adapters resolve npm batch shims to native entry points on
// Windows. Use the same entry points for version checks without a shell.
func harnessVersionLauncher(harness, path string, look cliLookup) (string, []string, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".bat", ".cmd":
	default:
		return path, nil, true
	}
	dir := filepath.Dir(path)
	switch harness {
	case "claude":
		executable := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
		return executable, nil, regularCLIFile(executable)
	case "codex":
		script := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
		if !regularCLIFile(script) {
			return "", nil, false
		}
		node := filepath.Join(dir, "node.exe")
		if !regularCLIFile(node) {
			var err error
			node, err = look("node")
			if err != nil {
				return "", nil, false
			}
		}
		ext := strings.ToLower(filepath.Ext(node))
		return node, []string{script}, ext != ".cmd" && ext != ".bat"
	default:
		return "", nil, false
	}
}

func regularCLIFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
