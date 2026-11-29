package codex

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
)

func resolveLauncher(exe string) (string, []string, error) {
	if exe == "" {
		var err error
		exe, err = exec.LookPath("codex")
		if err != nil {
			return "", nil, fmt.Errorf("codex: %w", err)
		}
	}
	if !isBatch(exe) {
		return exe, []string{"app-server"}, nil
	}
	// npm's Windows shim starts this JS entry point. Execute Node directly.
	dir, err := filepath.Abs(filepath.Dir(exe))
	if err != nil {
		return "", nil, fmt.Errorf("codex: resolve launcher: %w", err)
	}
	script := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
	if !regularFile(script) {
		return "", nil, fmt.Errorf("codex: %s is a batch launcher and %s does not exist", exe, script)
	}
	node := filepath.Join(dir, "node.exe")
	if !regularFile(node) {
		node, err = exec.LookPath("node")
		if err != nil {
			return "", nil, fmt.Errorf("codex: resolve Node for %s: %w", exe, err)
		}
		if isBatch(node) {
			return "", nil, fmt.Errorf("codex: expected a Node executable, found %s", node)
		}
	}
	return node, []string{script, "app-server"}, nil
}

func isBatch(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".bat", ".cmd":
		return true
	default:
		return false
	}
}

func regularFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// Strip the inherited C6 nesting variables before applying explicit overrides.
func childEnv(environ, extra []string) []string {
	out := make([]string, 0, len(environ)+len(extra))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		switch name {
		case "CLAUDECODE", "CLAUDE_PID", "CLAUDE_AGENT_SDK_VERSION", "CLAUDE_EFFORT":
			continue
		}
		if !strings.HasPrefix(name, "CLAUDE_CODE_") {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}

func sysProcAttr() *syscall.SysProcAttr {
	attr := &syscall.SysProcAttr{}
	// Pdeathsig is available on some platforms. Keep one portable launcher.
	f := reflect.ValueOf(attr).Elem().FieldByName("Pdeathsig")
	if sig := reflect.ValueOf(syscall.SIGKILL); f.IsValid() && f.CanSet() && f.Type() == sig.Type() {
		f.Set(sig)
	}
	return attr
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(p) >= stderrTailBytes {
		t.buf = append(t.buf[:0], p[len(p)-stderrTailBytes:]...)
	} else {
		if over := len(t.buf) + len(p) - stderrTailBytes; over > 0 {
			t.buf = t.buf[:copy(t.buf, t.buf[over:])]
		}
		t.buf = append(t.buf, p...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
