package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestDoctorParseAndDispatch(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"doctor", "--help"}, &stdout, &stderr); code != exitOK ||
		!strings.Contains(stdout.String(), "usage: amase doctor") || stderr.Len() != 0 {
		t.Fatalf("help exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := doctorWithDeps([]string{"extra"}, &stdout, &stderr, doctorDeps{}); code != exitUsage ||
		!strings.Contains(stderr.String(), "unexpected argument") {
		t.Fatalf("positional exit=%d stderr=%q", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := doctorWithDeps([]string{"--no-such-flag"}, &stdout, &stderr, doctorDeps{}); code != exitUsage ||
		!strings.Contains(stderr.String(), "flag provided but not defined") {
		t.Fatalf("unknown flag exit=%d stderr=%q", code, stderr.String())
	}
}

func TestDoctorChecks(t *testing.T) {
	const secretMarker = "gho_FAKE_SECRET_TOKEN_12345"

	type checkExpect struct {
		status  doctorStatus
		summary string
		absent  bool
	}

	makeHealthyDeps := func(t *testing.T, goos string, withUI bool) doctorDeps {
		t.Helper()
		root := t.TempDir()
		state := filepath.Join(root, "state")
		cwd := filepath.Join(root, "work")
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		if withUI {
			uiDir := filepath.Join(cwd, "ui")
			if err := os.MkdirAll(uiDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(uiDir, "package.json"), []byte(`{"name":"amase-ui"}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return doctorDeps{
			goos:    goos,
			goarch:  "amd64",
			cwd:     cwd,
			selfPID: 9999,
			now:     func() time.Time { return time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC) },
			look: func(name string) (string, error) {
				return "/fake/bin/" + name, nil
			},
			run: func(ctx context.Context, path string, args ...string) ([]byte, []byte, error) {
				deadline, ok := ctx.Deadline()
				maxTimeout := doctorProbeTimeout
				if strings.HasSuffix(path, "/gh") {
					maxTimeout = doctorGHAuthTimeout
				}
				if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > maxTimeout+time.Second {
					t.Fatalf("expected <=%s deadline for %s %v, got ok=%v deadline=%v", maxTimeout, path, args, ok, deadline)
				}
				switch {
				case strings.HasSuffix(path, "/git"):
					return []byte("git version 2.47.1\n"), nil, nil
				case strings.HasSuffix(path, "/claude"):
					return []byte("2.1.332 (Claude Code)\n"), nil, nil
				case strings.HasSuffix(path, "/codex"):
					return []byte("codex-cli 0.172.0\n"), nil, nil
				case strings.HasSuffix(path, "/gh"):
					return []byte("Logged in\n"), nil, nil
				case strings.HasSuffix(path, "/node"):
					return []byte("v22.11.0\n"), nil, nil
				default:
					return nil, nil, errors.New("unexpected command")
				}
			},
			stateDir: func() (string, error) { return state, nil },
			lock: func(string) (*os.File, error) {
				f, err := os.CreateTemp(t.TempDir(), "fake-lock-*")
				return f, err
			},
			webDist: func() (fs.FS, error) {
				return fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>amase</title>")}}, nil
			},
			listProcs: func(context.Context) ([]doctorProcess, error) {
				return []doctorProcess{{PID: 100, PPID: 10, Name: "bash"}, {PID: 101, PPID: 100, Name: "claude"}}, nil
			},
		}
	}

	for _, tc := range []struct {
		name      string
		setup     func(t *testing.T) doctorDeps
		wantCode  int
		wantOK    bool
		checks    map[string]checkExpect
		notSubstr string
	}{
		{
			name:     "healthy windows with ui source",
			setup:    func(t *testing.T) doctorDeps { return makeHealthyDeps(t, "windows", true) },
			wantCode: exitOK,
			wantOK:   true,
			checks: map[string]checkExpect{
				"git":             {status: doctorOK, summary: "git version 2.47.1"},
				"state_dir":       {status: doctorOK, summary: "(writable)"},
				"state_lock":      {status: doctorOK, summary: "state lock is free"},
				"claude":          {status: doctorOK, summary: "2.1.332"},
				"codex":           {status: doctorOK, summary: "codex-cli 0.172.0"},
				"gh":              {status: doctorOK, summary: "gh installed and authenticated"},
				"node":            {status: doctorInfo, summary: "v22.11.0"},
				"embedded_ui":     {status: doctorOK, summary: "index.html present"},
				"windows_shell":   {status: doctorInfo, summary: "PowerShell"},
				"stray_processes": {status: doctorOK, summary: "no stray"},
			},
		},
		{
			name:     "healthy linux without ui source",
			setup:    func(t *testing.T) doctorDeps { return makeHealthyDeps(t, "linux", false) },
			wantCode: exitOK,
			wantOK:   true,
			checks: map[string]checkExpect{
				"node":          {absent: true},
				"windows_shell": {absent: true},
				"git":           {status: doctorOK, summary: "git version 2.47.1"},
			},
		},
		{
			name: "missing git fails",
			setup: func(t *testing.T) doctorDeps {
				d := makeHealthyDeps(t, "linux", false)
				origLook := d.look
				d.look = func(name string) (string, error) {
					if name == "git" {
						return "", errors.New("not found")
					}
					return origLook(name)
				}
				return d
			},
			wantCode: exitCheck,
			wantOK:   false,
			checks: map[string]checkExpect{
				"git": {status: doctorFail, summary: "git not found"},
			},
		},
		{
			name: "unwritable state dir fails and skips lock",
			setup: func(t *testing.T) doctorDeps {
				d := makeHealthyDeps(t, "linux", false)
				fileAsDir := filepath.Join(t.TempDir(), "not-a-dir")
				if err := os.WriteFile(fileAsDir, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				d.stateDir = func() (string, error) { return fileAsDir, nil }
				return d
			},
			wantCode: exitCheck,
			wantOK:   false,
			checks: map[string]checkExpect{
				"state_dir":  {status: doctorFail},
				"state_lock": {status: doctorInfo, summary: "skipped"},
			},
		},
		{
			name: "locked state warns serve running",
			setup: func(t *testing.T) doctorDeps {
				d := makeHealthyDeps(t, "linux", false)
				d.lock = func(string) (*os.File, error) { return nil, errStateLocked }
				return d
			},
			wantCode: exitOK,
			wantOK:   true,
			checks: map[string]checkExpect{
				"state_lock": {status: doctorWarn, summary: "amase serve is running"},
			},
		},
		{
			name: "missing agent clis and unauthenticated gh warn without leaking tokens",
			setup: func(t *testing.T) doctorDeps {
				d := makeHealthyDeps(t, "linux", true)
				origLook := d.look
				d.look = func(name string) (string, error) {
					if name == "claude" || name == "codex" || name == "node" {
						return "", errors.New("missing")
					}
					return origLook(name)
				}
				origRun := d.run
				d.run = func(ctx context.Context, path string, args ...string) ([]byte, []byte, error) {
					if strings.HasSuffix(path, "/gh") {
						return []byte("Token: " + secretMarker), []byte("auth failed: " + secretMarker), errors.New("exit 1")
					}
					return origRun(ctx, path, args...)
				}
				d.webDist = func() (fs.FS, error) { return fstest.MapFS{}, nil }
				return d
			},
			wantCode:  exitOK,
			wantOK:    true,
			notSubstr: secretMarker,
			checks: map[string]checkExpect{
				"claude":      {status: doctorWarn, summary: "not found on PATH"},
				"codex":       {status: doctorWarn, summary: "not found on PATH"},
				"gh":          {status: doctorWarn, summary: "issue import unavailable"},
				"node":        {status: doctorInfo, summary: "node unavailable"},
				"embedded_ui": {status: doctorWarn, summary: "missing"},
			},
		},
		{
			name: "stray processes warn with pids",
			setup: func(t *testing.T) doctorDeps {
				d := makeHealthyDeps(t, "windows", false)
				d.listProcs = func(context.Context) ([]doctorProcess, error) {
					return []doctorProcess{
						{PID: 100, PPID: 10, Name: "explorer.exe"},
						{PID: 200, PPID: 100, Name: "claude.exe"},
						{PID: 4584, PPID: 7340, Name: "codex.exe"},
					}, nil
				}
				return d
			},
			wantCode:  exitOK,
			wantOK:    true,
			notSubstr: "PID 200",
			checks: map[string]checkExpect{
				"stray_processes": {status: doctorWarn, summary: "codex.exe (PID 4584)"},
			},
		},
		{
			name: "unsupported stray check reports info",
			setup: func(t *testing.T) doctorDeps {
				d := makeHealthyDeps(t, "darwin", false)
				d.listProcs = func(context.Context) ([]doctorProcess, error) {
					return nil, errStrayCheckUnsupported
				}
				return d
			},
			wantCode: exitOK,
			wantOK:   true,
			checks: map[string]checkExpect{
				"stray_processes": {status: doctorInfo, summary: "skipped on darwin"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := tc.setup(t)
			var tableOut, tableErr bytes.Buffer
			code := doctorWithDeps(nil, &tableOut, &tableErr, deps)
			if code != tc.wantCode || tableErr.Len() != 0 {
				t.Fatalf("table exit=%d stderr=%q\nstdout:\n%s", code, tableErr.String(), tableOut.String())
			}

			var jsonOut, jsonErr bytes.Buffer
			jcode := doctorWithDeps([]string{"--json"}, &jsonOut, &jsonErr, deps)
			if jcode != tc.wantCode || jsonErr.Len() != 0 {
				t.Fatalf("json exit=%d stderr=%q", jcode, jsonErr.String())
			}
			if tc.notSubstr != "" && (strings.Contains(tableOut.String(), tc.notSubstr) || strings.Contains(jsonOut.String(), tc.notSubstr)) {
				t.Fatalf("output leaked %q", tc.notSubstr)
			}

			var report doctorReport
			if err := json.Unmarshal(jsonOut.Bytes(), &report); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, jsonOut.String())
			}
			if report.OK != tc.wantOK {
				t.Fatalf("report.OK = %v, want %v", report.OK, tc.wantOK)
			}

			got := make(map[string]doctorCheck, len(report.Checks))
			for _, c := range report.Checks {
				got[c.Name] = c
			}
			for name, want := range tc.checks {
				c, ok := got[name]
				if want.absent {
					if ok {
						t.Errorf("check %q unexpectedly present: %+v", name, c)
					}
					continue
				}
				if !ok {
					t.Errorf("check %q missing from %+v", name, report.Checks)
					continue
				}
				if c.Status != want.status {
					t.Errorf("check %q status=%s, want %s (summary=%q)", name, c.Status, want.status, c.Summary)
				}
				if want.summary != "" && !strings.Contains(c.Summary, want.summary) {
					t.Errorf("check %q summary=%q, want %q", name, c.Summary, want.summary)
				}
				if (c.Status == doctorWarn || c.Status == doctorFail) && strings.TrimSpace(c.Fix) == "" {
					t.Errorf("check %q has status %s without a fix", name, c.Status)
				}
			}
		})
	}
}

func TestDoctorRealStateLockProbe(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("AMASE_HOME", stateDir)
	lockPath := filepath.Join(stateDir, "daemon.lock")
	held, err := lockFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			_ = held.Close()
		}
	})

	deps := doctorDeps{
		goos: "linux",
		look: func(string) (string, error) { return "/bin/true", nil },
		run:  func(context.Context, string, ...string) ([]byte, []byte, error) { return []byte("v1"), nil, nil },
		webDist: func() (fs.FS, error) {
			return fstest.MapFS{"index.html": {Data: []byte("ok")}}, nil
		},
		listProcs: func(context.Context) ([]doctorProcess, error) { return nil, nil },
	}

	var out bytes.Buffer
	if code := doctorWithDeps([]string{"--json"}, &out, &bytes.Buffer{}, deps); code != exitOK {
		t.Fatalf("locked doctor exit=%d", code)
	}
	var lockedReport doctorReport
	if err := json.Unmarshal(out.Bytes(), &lockedReport); err != nil {
		t.Fatal(err)
	}
	assertDoctorCheck(t, lockedReport, "state_lock", doctorWarn, "amase serve is running")

	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	released = true

	out.Reset()
	if code := doctorWithDeps([]string{"--json"}, &out, &bytes.Buffer{}, deps); code != exitOK {
		t.Fatalf("unlocked doctor exit=%d", code)
	}
	var freeReport doctorReport
	if err := json.Unmarshal(out.Bytes(), &freeReport); err != nil {
		t.Fatal(err)
	}
	assertDoctorCheck(t, freeReport, "state_lock", doctorOK, "state lock is free")

	// Doctor must have released the lock after probing.
	reacquired, err := lockFile(lockPath)
	if err != nil {
		t.Fatalf("lock leaked by doctor: %v", err)
	}
	_ = reacquired.Close()
}

func TestDoctorFindStrayProcessesAndProcDir(t *testing.T) {
	procRoot := t.TempDir()
	writeProc := func(pid, stat, cmdline string) {
		dir := filepath.Join(procRoot, pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeProc("10", "10 (bash) S 1 10 10 0 -1 0\n", "/bin/bash\x00")
	writeProc("20", "20 (claude) S 10 10 10 0 -1 0\n", "/usr/local/bin/claude\x00-p\x00")
	writeProc("30", "30 (codex (sub) 1) S 1 30 30 0 -1 0\n", "node\x00/opt/node_modules/@openai/codex/bin/codex.js\x00")
	writeProc("40", "40 (claude) S 999 40 40 0 -1 0\n", "/usr/local/bin/claude\x00")
	writeProc("50", "50 (codex-windows-sandbox-service) S 999 50 50 0 -1 0\n", "codex-windows-sandbox-service.exe\x00")

	procs, err := parseProcDir(procRoot)
	if err != nil {
		t.Fatal(err)
	}
	linuxStrays := findStrayProcesses(procs, 10, "linux")
	if len(linuxStrays) != 2 || linuxStrays[0].PID != 30 || linuxStrays[1].PID != 40 {
		t.Fatalf("linux strays = %+v, want PIDs 30 and 40", linuxStrays)
	}

	winProcs := []doctorProcess{
		{PID: 10, PPID: 0, Name: "explorer.exe"},
		{PID: 100, PPID: 10, Name: "claude.exe"},
		{PID: 200, PPID: 999, Name: "codex.exe"},
		{PID: 300, PPID: 999, Name: "codex-windows-sandbox-service.exe"},
		{PID: 400, PPID: 999, Name: "claude.exe"},
	}
	winStrays := findStrayProcesses(winProcs, 400, "windows")
	if len(winStrays) != 1 || winStrays[0].PID != 200 {
		t.Fatalf("windows strays = %+v, want PID 200", winStrays)
	}
}

func assertDoctorCheck(t *testing.T, report doctorReport, name string, wantStatus doctorStatus, wantSummary string) {
	t.Helper()
	for _, c := range report.Checks {
		if c.Name == name {
			if c.Status != wantStatus || !strings.Contains(c.Summary, wantSummary) {
				t.Fatalf("check %s = %+v, want status=%s summary~=%q", name, c, wantStatus, wantSummary)
			}
			return
		}
	}
	t.Fatalf("check %q not found in %+v", name, report.Checks)
}
