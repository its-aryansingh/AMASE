package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/its-aryansingh/amase/internal/runtime"
)

const (
	defaultStartTimeout = 30 * time.Second
	defaultCloseTimeout = 5 * time.Second
	streamDrainTimeout  = 2 * time.Second
	stderrTailBytes     = 4 << 10
)

// ErrResumeUnverified is returned for any Codex thread resume request.
var ErrResumeUnverified = errors.New("codex: thread resume is unverified")

// Adapter launches one isolated Codex app-server for each session.
type Adapter struct {
	Executable   string        // empty: resolve codex from PATH
	Model        string        // fallback when SessionSpec.Model is empty
	Effort       string        // empty: low
	Env          []string      // appended to the filtered parent environment
	Stderr       io.Writer     // optional copy of child stderr
	Logger       *slog.Logger  // optional protocol diagnostics
	EventBuffer  int           // zero: 256
	StartTimeout time.Duration // zero: 30 seconds
	CloseTimeout time.Duration // zero: 5 seconds
}

var _ runtime.Adapter = (*Adapter)(nil)

// Harness identifies the adapter.
func (a *Adapter) Harness() runtime.Harness { return runtime.Codex }

// Start implements runtime.Adapter.
func (a *Adapter) Start(ctx context.Context, spec runtime.SessionSpec, gate runtime.Gate) (runtime.Session, error) {
	s, err := a.StartSession(ctx, spec, gate)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// StartSession launches Codex and completes its handshake. ctx bounds the
// handshake. The returned session owns its subsequent lifetime.
func (a *Adapter) StartSession(ctx context.Context, spec runtime.SessionSpec, gate runtime.Gate) (*Session, error) {
	if spec.Model == "" {
		spec.Model = a.Model
	}
	if err := checkSpec(spec); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	exe, args, err := resolveLauncher(a.Executable)
	if err != nil {
		return nil, err
	}
	s, err := a.spawn(exe, args, spec, gate)
	if err != nil {
		return nil, err
	}
	timeout := a.StartTimeout
	if timeout <= 0 {
		timeout = defaultStartTimeout
	}
	handshake, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := s.conn.Initialize(handshake); err != nil {
		kill, stop := context.WithCancel(context.Background())
		stop()
		_ = s.Close(kill)
		return nil, fmt.Errorf("codex: handshake: %w%s", err, s.stderrSuffix())
	}
	return s, nil
}

func checkSpec(spec runtime.SessionSpec) error {
	if spec.Harness != "" && spec.Harness != runtime.Codex {
		return fmt.Errorf("codex: cannot start harness %q", spec.Harness)
	}
	if spec.ResumeID != "" {
		return ErrResumeUnverified
	}
	if !filepath.IsAbs(spec.Workdir) {
		return fmt.Errorf("codex: workdir %q is not an absolute path", spec.Workdir)
	}
	if fi, err := os.Stat(spec.Workdir); err != nil {
		return fmt.Errorf("codex: workdir: %w", err)
	} else if !fi.IsDir() {
		return fmt.Errorf("codex: workdir %q is not a directory", spec.Workdir)
	}
	if strings.HasPrefix(spec.Model, "-") || strings.ContainsAny(spec.Model, " \t\r\n") {
		return fmt.Errorf("codex: invalid model name %q", spec.Model)
	}
	return nil
}

// Session is a running Codex process and its app-server connection.
type Session struct {
	conn   *Conn
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *os.File
	stderr *tailBuffer
	grace  time.Duration
	cancel context.CancelFunc

	exited  chan struct{}
	waitErr error
	runDone chan struct{}

	closeOnce sync.Once
	closeErr  error
}

var _ runtime.Session = (*Session)(nil)

func (a *Adapter) spawn(exe string, args []string, spec runtime.SessionSpec, gate runtime.Gate) (*Session, error) {
	sctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(sctx, exe, args...)
	cmd.Dir = spec.Workdir
	cmd.Env = childEnv(os.Environ(), a.Env)
	cmd.SysProcAttr = sysProcAttr()
	cmd.WaitDelay = streamDrainTimeout
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	if a.Stderr != nil {
		cmd.Stderr = io.MultiWriter(stderr, a.Stderr)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("codex: stdin: %w", err)
	}
	// Own stdout so Wait cannot discard frames still buffered after exit.
	stdout, stdoutW, err := os.Pipe()
	if err != nil {
		cancel()
		stdin.Close()
		return nil, fmt.Errorf("codex: stdout: %w", err)
	}
	cmd.Stdout = stdoutW
	err = cmd.Start()
	stdoutW.Close()
	if err != nil {
		cancel()
		stdin.Close()
		stdout.Close()
		return nil, fmt.Errorf("codex: start %s: %w", filepath.Base(exe), err)
	}
	grace := a.CloseTimeout
	if grace <= 0 {
		grace = defaultCloseTimeout
	}
	s := &Session{
		cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr, grace: grace, cancel: cancel,
		exited: make(chan struct{}), runDone: make(chan struct{}),
		conn: NewConn(stdout, stdin, Config{
			Workdir: spec.Workdir, Model: spec.Model, Effort: a.Effort,
			Gate: gate, EventBuffer: a.EventBuffer, Logger: a.Logger,
		}),
	}
	go func() {
		s.waitErr = cmd.Wait()
		close(s.exited)
	}()
	go func() {
		_ = s.conn.Run(sctx)
		stdin.Close()
		stdout.Close()
		close(s.runDone)
	}()
	return s, nil
}

// ID returns the AMASE session ID.
func (s *Session) ID() string { return s.conn.ID() }

// ProviderID returns the Codex thread ID.
func (s *Session) ProviderID() string { return s.conn.ProviderID() }

// SendTurn writes a prompt to the session.
func (s *Session) SendTurn(ctx context.Context, prompt string) (int, error) {
	return s.conn.SendTurn(ctx, prompt)
}

// Interrupt requests cancellation of the running turn, if any.
func (s *Session) Interrupt(ctx context.Context) error { return s.conn.Interrupt(ctx) }

// Events returns the normalized event stream.
func (s *Session) Events() <-chan runtime.Event { return s.conn.Events() }

// PID returns the app-server launcher's process ID.
func (s *Session) PID() int { return s.cmd.Process.Pid }

// MalformedLines reports the number of skipped frames.
func (s *Session) MalformedLines() uint64 { return s.conn.MalformedLines() }

// Stderr returns the most recent 4 KiB of child stderr.
func (s *Session) Stderr() string { return s.stderr.String() }

// Close closes stdin, gives the process time to exit, and drains stdout.
// Repeated calls return the first result.
func (s *Session) Close(ctx context.Context) error {
	s.closeOnce.Do(func() { s.closeErr = s.shutdown(ctx) })
	return s.closeErr
}

func (s *Session) shutdown(ctx context.Context) error {
	_ = s.stdin.Close()
	grace := time.NewTimer(s.grace)
	defer grace.Stop()
	killed := false
	select {
	case <-s.exited:
	default:
		select {
		case <-s.exited:
		case <-grace.C:
			killed = true
		case <-ctx.Done():
			killed = true
		}
	}
	if killed {
		_ = s.cmd.Process.Kill()
		<-s.exited
	}
	drain := time.NewTimer(streamDrainTimeout)
	defer drain.Stop()
	select {
	case <-s.runDone:
	case <-drain.C:
		// A grandchild can still hold the pipe. Stop Run and unblock the reader.
		s.cancel()
		_ = s.stdout.Close()
		<-s.runDone
	}
	s.cancel()
	if !killed && s.waitErr != nil {
		return fmt.Errorf("codex: exited: %w%s", s.waitErr, s.stderrSuffix())
	}
	return nil
}

func (s *Session) stderrSuffix() string {
	tail := strings.TrimSpace(s.Stderr())
	if tail == "" {
		return ""
	}
	if cut := len(tail) - 1024; cut > 0 {
		for cut < len(tail) && !utf8.RuneStart(tail[cut]) {
			cut++
		}
		tail = "…" + tail[cut:]
	}
	return ": stderr: " + tail
}
