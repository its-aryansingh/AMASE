package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
)

// TestCrashHelperProcess is the daemon TestCrashRecovery kills. It runs only
// when that test re-executes the test binary; closing its stdin stops it.
func TestCrashHelperProcess(t *testing.T) {
	if os.Getenv("AMASE_CRASH_HELPER") != "1" {
		t.Skip("helper process for TestCrashRecovery")
	}
	signals := make(chan os.Signal, 2)
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		signals <- os.Interrupt
	}()
	adapter := runFakeAdapter{harness: runtime.Claude, turn: func(ctx context.Context, s *runFakeSession, _ string) error {
		if err := os.WriteFile(filepath.Join(s.spec.Workdir, "side-effect.txt"), []byte("written before the crash\n"), 0o644); err != nil {
			return err
		}
		s.emit(runtime.Event{Kind: runtime.ToolCall, Tool: "customTool", CallID: "c1"})
		s.gate.Decide(ctx, runtime.ApprovalRequest{
			SessionID: s.id, CallID: "c1", Turn: 1, Tool: "customTool", Source: runtime.SourceCanUseTool,
		})
		<-ctx.Done()
		return nil
	}}
	os.Exit(serveWithDeps([]string{"--repo", os.Getenv("AMASE_CRASH_REPO"), "--addr", "127.0.0.1:0"}, os.Stdout, os.Stderr, serveDeps{
		signals:  signals,
		adapters: map[runtime.Harness]runtime.Adapter{runtime.Claude: adapter},
		ui:       fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>crash</title>")}},
	}))
}

// TestCrashRecovery proves SPEC 4.12 against a real daemon process: kill it
// while a turn waits on an approval, tear the journal's last line, restart on
// the same state directory, and check every recovery step. A graceful stop and
// one more restart then prove a clean shutdown reports no recovery.
func TestCrashRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("starts and kills daemon processes")
	}
	repo, layout := runDemo(t)

	first := startCrashDaemon(t, repo)
	var repoID string
	for id := range crashState(t, first).Repos {
		repoID = id
	}
	sse, closeSSE := context.WithCancel(context.Background())
	events := serveSubscribe(t, sse, first.base, first.token)
	status, body := serveCall(t, first.base, first.token, http.MethodPost, "/api/tasks",
		map[string]any{"repo": repoID, "harness": "claude", "prompt": "crash during an approval"})
	var created struct {
		TaskID string `json:"task_id"`
	}
	if status != http.StatusCreated || json.Unmarshal([]byte(body), &created) != nil || created.TaskID == "" {
		t.Fatalf("create %d %s", status, body)
	}
	serveAwait(t, events, event.ApprovalRequested)
	closeSSE()
	worktree := crashState(t, first).Tasks[created.TaskID].Worktree
	if _, err := os.Stat(filepath.Join(worktree, "side-effect.txt")); err != nil {
		t.Fatalf("the agent's side effect was not on disk before the crash: %v", err)
	}

	first.kill()

	// A crash can also leave the journal's last line half written.
	torn := `{"seq":999999,"torn":`
	f, err := os.OpenFile(layout.Events(), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(torn); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	// Starting at all proves the OS released the state lock and the tail was repaired.
	second := startCrashDaemon(t, repo)
	wantLine := "Recovered from the previous run (unclean shutdown): 1 interrupted turn(s), 1 expired approval(s), 1 post-crash snapshot(s)"
	if !strings.Contains(second.stdout.String(), wantLine) {
		t.Fatalf("recovery summary missing\nstdout:\n%s\nstderr:\n%s", second.stdout, second.stderr)
	}
	st := crashState(t, second)
	if st.Daemon.PrevShutdown != event.ShutdownUnclean {
		t.Fatalf("prev_shutdown = %q, want unclean", st.Daemon.PrevShutdown)
	}
	task := st.Tasks[created.TaskID]
	if task == nil || len(task.Turns) != 1 || task.Turns[0].Status != event.StatusInterrupted {
		t.Fatalf("task after restart: %+v", task)
	}
	postCrash := task.Turns[0].Checkpoints["post-crash"]
	if postCrash == "" {
		t.Fatalf("no post-crash checkpoint: %+v", task.Turns[0].Checkpoints)
	}
	expired := 0
	for _, a := range st.Approvals {
		if a.Task == created.TaskID && a.State == event.StateExpired {
			expired++
		}
	}
	if expired != 1 {
		t.Fatalf("expired approvals for the task = %d, want 1: %+v", expired, st.Approvals)
	}
	out, err := exec.Command("git", "-C", repo, "show", postCrash+":side-effect.txt").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "written before the crash") {
		t.Fatalf("post-crash snapshot lacks the side effect: %v %s", err, out)
	}

	sse2, closeSSE2 := context.WithCancel(context.Background())
	defer closeSSE2()
	replay := serveSubscribe(t, sse2, second.base, second.token)
	var restart event.DaemonStartedData
	for restart.PrevShutdown != event.ShutdownUnclean {
		w := serveAwait(t, replay, event.DaemonStarted)
		if err := json.Unmarshal(w.Data, &restart); err != nil {
			t.Fatal(err)
		}
	}
	if !restart.PossibleReceiptGap || restart.TornTailBytes != int64(len(torn)) ||
		restart.InterruptedTurns != 1 || restart.ExpiredApprovals != 1 {
		t.Fatalf("DaemonStarted after the crash: %+v", restart)
	}
	closeSSE2()

	var audit struct {
		OK bool `json:"ok"`
	}
	status, body = serveCall(t, second.base, second.token, http.MethodGet, "/api/audit/verify", nil)
	if status != http.StatusOK || json.Unmarshal([]byte(body), &audit) != nil || !audit.OK {
		t.Fatalf("receipt chain after the crash: %d %s", status, body)
	}
	second.stop(t)

	third := startCrashDaemon(t, repo)
	if st := crashState(t, third); st.Daemon.PrevShutdown != event.ShutdownClean {
		t.Fatalf("prev_shutdown after a graceful stop = %q, want clean", st.Daemon.PrevShutdown)
	}
	if strings.Contains(third.stdout.String(), "Recovered from the previous run") {
		t.Fatalf("a clean restart reported a recovery:\n%s", third.stdout)
	}
	third.stop(t)
}

var signInLine = regexp.MustCompile(`Open (http://127\.0\.0\.1:\d+)/\?t=([A-Za-z0-9_-]+)`)

type crashDaemon struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *syncBuffer
	stderr  *syncBuffer
	base    string
	token   string
	done    chan struct{}
	waitErr error
}

func startCrashDaemon(t *testing.T, repo string) *crashDaemon {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "AMASE_CRASH_HELPER=1", "AMASE_CRASH_REPO="+repo)
	d := &crashDaemon{cmd: cmd, stdout: &syncBuffer{}, stderr: &syncBuffer{}, done: make(chan struct{})}
	cmd.Stderr = d.stderr
	var err error
	if d.stdin, err = cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan []string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			line := sc.Text()
			d.stdout.Write([]byte(line + "\n"))
			if m := signInLine.FindStringSubmatch(line); m != nil {
				select {
				case ready <- m:
				default:
				}
			}
		}
		d.waitErr = cmd.Wait()
		close(d.done)
	}()
	t.Cleanup(d.kill)
	select {
	case m := <-ready:
		d.base, d.token = m[1], m[2]
	case <-d.done:
		t.Fatalf("daemon exited before serving: %v\nstdout:\n%s\nstderr:\n%s", d.waitErr, d.stdout, d.stderr)
	case <-time.After(60 * time.Second):
		t.Fatalf("daemon did not start\nstdout:\n%s\nstderr:\n%s", d.stdout, d.stderr)
	}
	return d
}

// kill ends the daemon the way a crash would: no shutdown path runs.
func (d *crashDaemon) kill() {
	select {
	case <-d.done:
		return
	default:
	}
	_ = d.cmd.Process.Kill()
	<-d.done
}

// stop asks the daemon to shut down and requires a clean exit.
func (d *crashDaemon) stop(t *testing.T) {
	t.Helper()
	if err := d.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.done:
	case <-time.After(30 * time.Second):
		d.kill()
		t.Fatalf("daemon did not stop\nstdout:\n%s\nstderr:\n%s", d.stdout, d.stderr)
	}
	if d.waitErr != nil || !strings.Contains(d.stdout.String(), "Ledger OK") {
		t.Fatalf("graceful stop: %v\nstdout:\n%s\nstderr:\n%s", d.waitErr, d.stdout, d.stderr)
	}
}

func crashState(t *testing.T, d *crashDaemon) store.State {
	t.Helper()
	var st store.State
	status, body := serveCall(t, d.base, d.token, http.MethodGet, "/api/state", nil)
	if status != http.StatusOK || json.Unmarshal([]byte(body), &st) != nil {
		t.Fatalf("state %d %s", status, body)
	}
	return st
}
