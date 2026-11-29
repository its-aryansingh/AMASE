package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
	"github.com/its-aryansingh/toolgate/ledger"
)

func TestParseServe(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"missing repo", nil, "at least one --repo"},
		{"blank repo", []string{"--repo", " "}, "--repo cannot be empty"},
		{"wide bind", []string{"--repo", ".", "--addr", "0.0.0.0:7357"}, "127.0.0.1 or localhost"},
		{"lan bind", []string{"--repo", ".", "--addr", "192.168.1.5:7357"}, "127.0.0.1 or localhost"},
		{"ipv6 loopback", []string{"--repo", ".", "--addr", "[::1]:7357"}, "127.0.0.1 or localhost"},
		{"no port", []string{"--repo", ".", "--addr", "127.0.0.1"}, "host:port"},
		{"bad policy", []string{"--repo", ".", "--policy", "open"}, "--policy must be standard"},
		{"bad timeout", []string{"--repo", ".", "--approval-timeout", "0s"}, "must be positive"},
		{"trailing", []string{"--repo", ".", "extra"}, "unexpected argument"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseServe(tt.args, io.Discard); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("parse error = %v, want %q", err, tt.want)
			}
		})
	}
	opts, err := parseServe([]string{"--repo", "a", "--repo", "b", "--addr", "localhost:0", "--allow-network"}, io.Discard)
	if err != nil || len(opts.repos) != 2 || opts.addr != "127.0.0.1:0" || !opts.policy.AllowNetwork ||
		opts.approvalTimeout != 10*time.Minute {
		t.Fatalf("opts = %+v, err = %v", opts, err)
	}
	if opts, err = parseServe([]string{"--repo", "a"}, io.Discard); err != nil || opts.addr != defaultServeAddr {
		t.Fatalf("default addr = %q, err = %v", opts.addr, err)
	}
	var help bytes.Buffer
	if code := run([]string{"serve", "--help"}, &help, io.Discard); code != exitOK || !strings.Contains(help.String(), "usage: amase serve") {
		t.Fatalf("help exit=%d out=%s", code, &help)
	}
}

// TestServeEndToEnd drives the real daemon, API and command adapter over
// HTTP: sign-in, snapshot, SSE, task creation, a REST approval, the ledger,
// and shutdown while an SSE stream is still open.
func TestServeEndToEnd(t *testing.T) {
	repo, _ := runDemo(t)
	approved := make(chan struct{})
	adapter := runFakeAdapter{harness: runtime.Claude, turn: func(ctx context.Context, s *runFakeSession, _ string) error {
		s.emit(runtime.Event{Kind: runtime.ToolCall, Tool: "customTool", CallID: "c1"})
		d := s.gate.Decide(ctx, runtime.ApprovalRequest{
			SessionID: s.id, CallID: "c1", Turn: 1, Tool: "customTool", Source: runtime.SourceCanUseTool,
		})
		if d.Verdict != runtime.Allow {
			return fmt.Errorf("decision = %+v, want a human allow", d)
		}
		close(approved)
		s.emit(runtime.Event{Kind: runtime.ToolResult, CallID: "c1"})
		s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusOK})
		return nil
	}}

	signals := make(chan os.Signal, 2)
	ready := make(chan string, 1)
	var stdout, stderr syncBuffer
	done := make(chan int, 1)
	finished := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-finished:
			return
		default:
		}
		for range 2 {
			select {
			case signals <- os.Interrupt:
			default:
			}
		}
		select {
		case <-finished:
		case <-time.After(30 * time.Second):
			t.Error("daemon did not stop during cleanup")
		}
	})
	go func() {
		defer close(finished)
		done <- serveWithDeps([]string{"--repo", repo, "--addr", "127.0.0.1:0"}, &stdout, &stderr, serveDeps{
			signals:  signals,
			adapters: map[runtime.Harness]runtime.Adapter{runtime.Claude: adapter},
			ui:       fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>amase-ui</title>")}},
			ready:    func(u string) { ready <- u },
		})
	}()
	var signIn string
	select {
	case signIn = <-ready:
	case code := <-done:
		t.Fatalf("serve exited %d: %s", code, stderr.String())
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not start")
	}
	u, err := url.Parse(signIn)
	if err != nil {
		t.Fatal(err)
	}
	base, token := "http://"+u.Host, u.Query().Get("t")
	if len(token) != 43 || !strings.Contains(stdout.String(), "Open "+signIn) {
		t.Fatalf("token %q, stdout %s", token, stdout.String())
	}

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(signIn)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Set-Cookie"), "amase_session=") {
		t.Fatalf("sign-in status %d cookie %q", resp.StatusCode, resp.Header.Get("Set-Cookie"))
	}
	if status, body := serveCall(t, base, "", http.MethodGet, "/", nil); status != 200 || !strings.Contains(body, "amase-ui") {
		t.Fatalf("ui %d %s", status, body)
	}
	if status, _ := serveCall(t, base, "", http.MethodGet, "/api/state", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated state = %d", status)
	}

	var state store.State
	status, body := serveCall(t, base, token, http.MethodGet, "/api/state", nil)
	if status != 200 || json.Unmarshal([]byte(body), &state) != nil || len(state.Repos) != 1 {
		t.Fatalf("state %d %s", status, body)
	}
	var repoID string
	for id := range state.Repos {
		repoID = id
	}

	sseCtx, closeSSE := context.WithCancel(context.Background())
	defer closeSSE()
	events := serveSubscribe(t, sseCtx, base, token)

	if status, body := serveCall(t, base, token, http.MethodPost, "/api/tasks",
		map[string]any{"repo": filepath.Join(t.TempDir(), "elsewhere"), "harness": "claude", "prompt": "x"}); status != 400 ||
		!strings.Contains(body, "unknown_repo") {
		t.Fatalf("unregistered repo %d %s", status, body)
	}
	status, body = serveCall(t, base, token, http.MethodPost, "/api/tasks",
		map[string]any{"repo": repoID, "harness": "claude", "prompt": "first"})
	if status != http.StatusCreated || !strings.Contains(body, `"task_id"`) {
		t.Fatalf("create %d %s", status, body)
	}

	request := serveAwait(t, events, event.ApprovalRequested)
	var pending event.ApprovalRequestedData
	if err := json.Unmarshal(request.Data, &pending); err != nil || pending.ApprovalID == "" {
		t.Fatalf("approval data %s: %v", request.Data, err)
	}
	if status, body := serveCall(t, base, token, http.MethodPost, "/api/approvals/"+pending.ApprovalID,
		map[string]any{"decision": "allow"}); status != http.StatusNoContent {
		t.Fatalf("approve %d %s", status, body)
	}
	select {
	case <-approved:
	case <-time.After(30 * time.Second):
		t.Fatal("approval did not reach the session")
	}
	if status, body := serveCall(t, base, token, http.MethodPost, "/api/approvals/"+pending.ApprovalID,
		map[string]any{"decision": "deny"}); status != http.StatusConflict {
		t.Fatalf("second decision %d %s", status, body)
	}
	serveAwait(t, events, event.TurnCompleted)

	var audit struct {
		OK      bool `json:"ok"`
		Records int  `json:"records"`
	}
	// Receipts use their own queue, so the approval's receipt can land after
	// TurnCompleted; poll until it is durable.
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		status, body = serveCall(t, base, token, http.MethodGet, "/api/audit/verify", nil)
		if status != 200 || json.Unmarshal([]byte(body), &audit) != nil || !audit.OK {
			t.Fatalf("verify %d %s", status, body)
		}
		if audit.Records >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no durable receipt: %s", body)
		}
	}

	signals <- os.Interrupt
	select {
	case code := <-done:
		if code != exitOK || !strings.Contains(stdout.String(), "Ledger OK") {
			t.Fatalf("exit %d\nstdout %s\nstderr %s", code, stdout.String(), stderr.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("shutdown blocked with an SSE stream open")
	}
}

func serveCall(t *testing.T, base, token, method, path string, body any) (int, string) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, base+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-AMASE-CSRF", "1")
	}
	resp, err := serveClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(out)
}

var serveClient = &http.Client{Timeout: 30 * time.Second}

type serveWire struct {
	Type event.Type      `json:"type"`
	Data json.RawMessage `json:"data"`
}

func serveSubscribe(t *testing.T, ctx context.Context, base, token string) <-chan serveWire {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("events status %d", resp.StatusCode)
	}
	out := make(chan serveWire, 256)
	go func() {
		defer resp.Body.Close()
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		amase := false
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "event: amase":
				amase = true
			case amase && strings.HasPrefix(line, "data: "):
				amase = false
				var w serveWire
				if json.Unmarshal([]byte(line[len("data: "):]), &w) == nil {
					select {
					case out <- w:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()
	return out
}

func serveAwait(t *testing.T, events <-chan serveWire, want event.Type) serveWire {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case w, ok := <-events:
			if !ok {
				t.Fatalf("event stream closed before %s", want)
			}
			if w.Type == want {
				return w
			}
		case <-deadline:
			t.Fatalf("no %s event", want)
		}
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestDaemonStateLock(t *testing.T) {
	t.Setenv("AMASE_HOME", filepath.Join(t.TempDir(), "state"))
	first, err := newDaemon(daemonOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if second, err := newDaemon(daemonOptions{}); err == nil || !strings.Contains(err.Error(), "another amase daemon") {
		if second != nil {
			second.Close(context.Background())
		}
		t.Fatalf("second daemon err = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	third, err := newDaemon(daemonOptions{})
	if err != nil {
		t.Fatalf("daemon after release: %v", err)
	}
	if err := third.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFinalAudit(t *testing.T) {
	writeChain := func(t *testing.T, layout paths.Layout, n int) {
		t.Helper()
		j, err := ledger.Open(layout.Receipts(), false)
		if err != nil {
			t.Fatal(err)
		}
		for i := range n {
			if _, err := j.Append("receipt", "s", "amase", map[string]int{"i": i}); err != nil {
				t.Fatal(err)
			}
		}
		if err := j.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name    string
		records int
		boot    int64
		tamper  func(t *testing.T, path string)
		want    string
		code    int
	}{
		{"no ledger, no receipts", 0, 0, nil, "Ledger OK: no receipts", exitOK},
		{"no ledger, receipts committed", 0, 1, nil, "Ledger BROKEN", exitCheck},
		{"intact", 3, 2, nil, "Ledger OK: receipts=3", exitOK},
		{"shorter than this boot", 2, 3, nil, "2 records on disk, 3 committed", exitCheck},
		{"torn tail", 2, 2, func(t *testing.T, path string) {
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err := f.WriteString(`{"seq":3`); err != nil {
				t.Fatal(err)
			}
		}, "last record is incomplete", exitCheck},
	} {
		t.Run(tt.name, func(t *testing.T) {
			layout := paths.Layout{Root: t.TempDir()}
			if err := layout.Ensure(); err != nil {
				t.Fatal(err)
			}
			if tt.records > 0 {
				writeChain(t, layout, tt.records)
			}
			if tt.tamper != nil {
				tt.tamper(t, layout.Receipts())
			}
			var out strings.Builder
			code := finalAudit(layout, tt.boot, func(f string, a ...any) { fmt.Fprintf(&out, f+"\n", a...) }, exitOK)
			if code != tt.code || !strings.Contains(out.String(), tt.want) {
				t.Fatalf("code %d out %q, want %d %q", code, out.String(), tt.code, tt.want)
			}
		})
	}
}
