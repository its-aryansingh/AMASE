package codex

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestResolveLauncher(t *testing.T) {
	dir := t.TempDir()
	batch := filepath.Join(dir, "codex.CMD")
	script := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
	if _, _, err := resolveLauncher(batch); err == nil {
		t.Fatal("resolved a shim without a script")
	}
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pathDir := t.TempDir()
	pathNode := filepath.Join(pathDir, "node")
	if runtime.GOOS == "windows" {
		pathNode += ".exe"
		t.Setenv("PATHEXT", ".EXE;.BAT;.CMD")
	}
	t.Setenv("PATH", pathDir)
	if err := os.WriteFile(pathNode, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	assertLaunch := func(exe, want string, wantArgs ...string) {
		t.Helper()
		got, args, err := resolveLauncher(exe)
		if err != nil || got != want || !reflect.DeepEqual(args, wantArgs) {
			t.Fatalf("resolveLauncher(%q) = %q, %q, %v, want %q, %q", exe, got, args, err, want, wantArgs)
		}
	}
	assertLaunch(batch, pathNode, script, "app-server")
	localNode := filepath.Join(dir, "node.exe")
	if err := os.WriteFile(localNode, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	assertLaunch(batch, localNode, script, "app-server")
	assertLaunch(filepath.Join(dir, "codex.bat"), localNode, script, "app-server")
	assertLaunch(filepath.Join(dir, "codex.exe"), filepath.Join(dir, "codex.exe"), "app-server")
}

func TestChildEnvStripsInheritedNestingVariables(t *testing.T) {
	environ := []string{
		"claudecode=1", "Claude_Code_Session_Id=2", "CLAUDE_CODE_CHILD_SESSION=3",
		"CLAUDE_CODE_MESSAGING_TOKEN=4", "CLAUDE_CODE_EXECPATH=5", "CLAUDE_PID=6",
		"CLAUDE_AGENT_SDK_VERSION=7", "CLAUDE_EFFORT=8",
		"PATH=bin", `=C:=C:\work`, "CLAUDE_CONFIG_DIR=kept",
	}
	got := childEnv(environ, []string{"EXTRA=yes"})
	want := []string{"PATH=bin", `=C:=C:\work`, "CLAUDE_CONFIG_DIR=kept", "EXTRA=yes"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("childEnv = %q, want %q", got, want)
	}
}
