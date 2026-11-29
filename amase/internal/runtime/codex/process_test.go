package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/runtime"
)

const childMode = "AMASE_WP31_TEST_CHILD"

func TestMain(m *testing.M) {
	if mode := os.Getenv(childMode); mode != "" {
		if err := fakeServer(mode); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeServer(mode string) error {
	if len(os.Args) != 2 || os.Args[1] != "app-server" {
		return fmt.Errorf("unexpected argv: %q", os.Args[1:])
	}
	for _, name := range []string{"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_PID", "CLAUDE_AGENT_SDK_VERSION", "CLAUDE_EFFORT"} {
		if _, ok := os.LookupEnv(name); ok {
			return fmt.Errorf("inherited %s", name)
		}
	}
	if mode == "silent" || mode == "descendant" {
		time.Sleep(time.Hour)
		return nil
	}
	in := json.NewDecoder(os.Stdin)
	next := func(id string, method string) (json.RawMessage, error) {
		var f frame
		if err := in.Decode(&f); err != nil {
			return nil, err
		}
		if string(f.ID) != id || f.Method != method {
			return nil, fmt.Errorf("expected %s (%s), received %s (%s)", method, id, f.Method, f.ID)
		}
		return f.Params, nil
	}
	if _, err := next("1", "initialize"); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, `{"id":1,"result":{}}`)
	if _, err := next("", "initialized"); err != nil {
		return err
	}
	raw, err := next("2", "thread/start")
	if err != nil {
		return err
	}
	var thread threadStartParams
	if err := json.Unmarshal(raw, &thread); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	dir, err := os.Stat(thread.Cwd)
	if err != nil {
		return err
	}
	wd, err := os.Stat(cwd)
	if err != nil {
		return err
	}
	if !os.SameFile(dir, wd) || thread.Model != os.Getenv("AMASE_WP31_EXPECTED_MODEL") ||
		thread.ApprovalPolicy != "untrusted" || thread.Sandbox != "workspace-write" || !thread.Ephemeral {
		return fmt.Errorf("unexpected thread/start: %+v", thread)
	}
	fmt.Fprint(os.Stderr, strings.Repeat("x", 4600)+"stderr tail\n")
	if mode == "reject" {
		fmt.Fprintln(os.Stdout, strings.Replace(goodThread, `"untrusted"`, `"never"`, 1))
		return nil
	}
	if mode == "rpc-error" {
		fmt.Fprintln(os.Stdout, `{"id":2,"error":{"code":-32602,"message":"private handshake diagnostic"}}`)
		return nil
	}
	if mode == "spawn-descendant" {
		if err := spawnDescendant(); err != nil {
			return err
		}
	}
	fmt.Fprintln(os.Stdout, goodThread)
	if mode == "hang" || mode == "spawn-descendant" {
		time.Sleep(time.Hour)
		return nil
	}
	if mode == "exit-error" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return errors.New("private process diagnostic")
	}
	raw, err = next("3", "turn/start")
	if err != nil {
		return err
	}
	var turn turnStartParams
	if err := json.Unmarshal(raw, &turn); err != nil {
		return err
	}
	if turn.ThreadID != "thread" || turn.Model != thread.Model || turn.Effort != "medium" ||
		len(turn.Input) != 1 || turn.Input[0].Text != "hello" {
		return fmt.Errorf("unexpected turn/start: %+v", turn)
	}
	fmt.Fprintln(os.Stdout, "non-JSON child output")
	fmt.Fprintln(os.Stdout, turnAck)
	fmt.Fprintln(os.Stdout, `{"method":"turn/completed","params":{"turn":{"id":"turn-1","status":"completed"}}}`)
	if mode == "graceful" {
		// Wait for the adapter to signal close via stdin.
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			return err
		}
	}
	return nil
}

func spawnDescendant() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.Command(exe, "app-server")
	child.Env = append(os.Environ(), childMode+"=descendant")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		return err
	}
	return os.WriteFile("descendant.pid", []byte(strconv.Itoa(child.Process.Pid)), 0o600)
}

func processCase(t *testing.T, mode, model string) (*Adapter, runtime.SessionSpec) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a := &Adapter{
		Executable: exe, Model: model, Effort: "medium", StartTimeout: 5 * time.Second,
		Env: []string{childMode + "=" + mode, "AMASE_WP31_EXPECTED_MODEL=" + model},
	}
	return a, runtime.SessionSpec{Workdir: t.TempDir(), Harness: runtime.Codex}
}

func TestProcessIgnoresExpiredStartContextAndDrainsOnClose(t *testing.T) {
	for _, mode := range []string{"graceful", "drain"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("CLAUDECODE", "1")
			t.Setenv("CLAUDE_CODE_SESSION_ID", "parent")
			a, spec := processCase(t, mode, "fallback-model")
			var stderr bytes.Buffer
			mirrored := make(chan struct{})
			a.Stderr = writerFunc(func(p []byte) (int, error) {
				n, err := stderr.Write(p)
				if stderr.Len() == 4612 {
					close(mirrored)
				}
				return n, err
			})
			if mode == "drain" {
				a.Model, spec.Model = "unused-model", "fallback-model"
			}
			ctx, cancel := context.WithCancel(t.Context())
			s, err := a.StartSession(ctx, spec, nil)
			cancel()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close(context.Background()) })
			if a.Harness() != runtime.Codex || s.ProviderID() != "thread" || s.PID() <= 0 {
				t.Fatalf("started harness=%q provider=%q pid=%d", a.Harness(), s.ProviderID(), s.PID())
			}
			if n, err := s.SendTurn(t.Context(), "hello"); n != 1 || err != nil {
				t.Fatalf("SendTurn = %d, %v", n, err)
			}
			if err := s.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(t.Context()); err != nil {
				t.Fatalf("second Close = %v", err)
			}
			var kinds []runtime.EventKind
			for ev := range s.Events() {
				kinds = append(kinds, ev.Kind)
				if ev.Kind == runtime.TurnCompleted && ev.Status != runtime.StatusOK {
					t.Fatalf("completion = %+v", ev)
				}
			}
			if want := []runtime.EventKind{runtime.TurnStarted, runtime.UsageEvent, runtime.TurnCompleted}; !reflect.DeepEqual(kinds, want) {
				t.Fatalf("events = %v, want %v", kinds, want)
			}
			mirrorCtx, stopMirror := context.WithTimeout(t.Context(), 2*time.Second)
			defer stopMirror()
			await(t, mirrorCtx, mirrored)
			if s.MalformedLines() != 1 || len(s.Stderr()) != 4096 ||
				!strings.HasSuffix(s.Stderr(), "stderr tail\n") || stderr.Len() != 4612 {
				t.Fatalf("malformed=%d stderr tail=%d mirrored stderr=%d", s.MalformedLines(), len(s.Stderr()), stderr.Len())
			}
		})
	}
}

func TestProcessCloseKillsAfterGrace(t *testing.T) {
	a, spec := processCase(t, "hang", "")
	a.CloseTimeout = 50 * time.Millisecond
	s, err := a.StartSession(t.Context(), spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := s.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < a.CloseTimeout || elapsed > 4*time.Second {
		t.Fatalf("Close took %v with grace %v", elapsed, a.CloseTimeout)
	}
	if s.cmd.ProcessState.Success() {
		t.Fatal("child shut down without being killed")
	}
	if _, ok := <-s.Events(); ok {
		t.Fatal("Events still open")
	}
}

func TestProcessStartFailures(t *testing.T) {
	t.Run("unguarded thread", func(t *testing.T) {
		a, spec := processCase(t, "reject", "")
		s, err := a.Start(t.Context(), spec, nil)
		if s != nil || err == nil || !strings.Contains(err.Error(), "approvalPolicy") || strings.Contains(err.Error(), "stderr tail") {
			t.Fatalf("Start = %v, %v", s, err)
		}
	})
	t.Run("RPC error diagnostics", func(t *testing.T) {
		a, spec := processCase(t, "rpc-error", "")
		s, err := a.Start(t.Context(), spec, nil)
		if s != nil || err == nil || !strings.Contains(err.Error(), "-32602") || strings.Contains(err.Error(), "private") {
			t.Fatalf("Start = %v, %v", s, err)
		}
	})
	t.Run("handshake timeout", func(t *testing.T) {
		a, spec := processCase(t, "silent", "")
		a.StartTimeout = 100 * time.Millisecond
		s, err := a.Start(t.Context(), spec, nil)
		if s != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Start = %v, %v", s, err)
		}
	})
}

func TestProcessExitErrorKeepsStderrForExplicitDiagnostics(t *testing.T) {
	a, spec := processCase(t, "exit-error", "")
	s, err := a.StartSession(t.Context(), spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Close(t.Context())
	var exit *exec.ExitError
	if !errors.As(err, &exit) || strings.Contains(err.Error(), "private") ||
		!strings.Contains(s.Stderr(), "private process diagnostic") {
		t.Fatalf("Close = %v, diagnostic available = %t", err, strings.Contains(s.Stderr(), "private"))
	}
}

func TestProcessCloseWithBlockedStderrMirror(t *testing.T) {
	a, spec := processCase(t, "hang", "")
	a.CloseTimeout = 10 * time.Second
	entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	a.Stderr = writerFunc(func([]byte) (int, error) {
		close(entered)
		<-release
		close(returned)
		return 0, io.ErrClosedPipe
	})
	defer closeRelease(release)
	s, err := a.StartSession(t.Context(), spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
	defer stop()
	await(t, ctx, entered)
	longWait := make(chan error, 1)
	go func() { longWait <- s.Close(ctx) }()
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := s.Close(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close(short) = %v", err)
	}
	if err := await(t, ctx, longWait); err != nil {
		t.Fatalf("Close(long) = %v", err)
	}
	if !strings.HasSuffix(s.Stderr(), "stderr tail\n") {
		t.Fatal("blocked mirror prevented stderr capture")
	}
	close(release)
	await(t, ctx, returned)
}

func TestSessionSpecValidation(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "not-a-directory")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, spec := range []runtime.SessionSpec{
		{Workdir: ".", Harness: runtime.Codex},
		{Workdir: root, Harness: runtime.Claude},
		{Workdir: filepath.Join(root, "missing")},
		{Workdir: file},
		{Workdir: root, Model: "--override"},
		{Workdir: root, Model: "two models"},
	} {
		if err := checkSpec(spec); err == nil {
			t.Errorf("accepted spec %+v", spec)
		}
	}
	if err := checkSpec(runtime.SessionSpec{Workdir: root, Model: "pinned-model"}); err != nil {
		t.Fatal(err)
	}
	if err := checkSpec(runtime.SessionSpec{Workdir: root, ResumeID: "old-thread"}); !errors.Is(err, ErrResumeUnverified) {
		t.Fatalf("resume validation = %v", err)
	}
}
