package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/store"
	"github.com/its-aryansingh/amase/internal/telemetry"
)

func TestOTelFlagParsing(t *testing.T) {
	for _, tc := range []struct {
		name, bad, endpoint, file string
		args                      []string
		stdout, content           bool
	}{
		{name: "off by default"},
		{name: "HTTP", args: []string{"--otel-endpoint", "http://127.0.0.1:4318"}, endpoint: "http://127.0.0.1:4318"},
		{name: "IPv6", args: []string{"--otel-endpoint=https://[::1]:4318/base"}, endpoint: "https://[::1]:4318/base"},
		{name: "file", args: []string{"--otel-file", "path with spaces.jsonl", "--otel-content", "--otel-stdout=false"}, file: "path with spaces.jsonl", content: true},
		{name: "stdout", args: []string{"--otel-stdout"}, stdout: true},
		{name: "endpoint with file", args: []string{"--otel-endpoint=http://localhost:4318", "--otel-file=a"}, bad: "--otel-endpoint, --otel-file"},
		{name: "endpoint with stdout", args: []string{"--otel-endpoint=http://localhost:4318", "--otel-stdout"}, bad: "--otel-endpoint, --otel-file"},
		{name: "stdout with file", args: []string{"--otel-stdout", "--otel-file=a"}, bad: "--otel-endpoint, --otel-file"},
		{name: "relative URL", args: []string{"--otel-endpoint=localhost:4318"}, bad: "absolute HTTP or HTTPS URL"},
		{name: "wrong scheme", args: []string{"--otel-endpoint=ftp://localhost:4318"}, bad: "absolute HTTP or HTTPS URL"},
		{name: "missing host", args: []string{"--otel-endpoint=https:///anything"}, bad: "absolute HTTP or HTTPS URL"},
		{name: "invalid port", args: []string{"--otel-endpoint=http://localhost:65536"}, bad: "valid host and port"},
		{name: "empty port", args: []string{"--otel-endpoint=http://localhost:"}, bad: "valid host and port"},
		{name: "empty endpoint", args: []string{"--otel-endpoint="}, bad: "--otel-endpoint"},
		{name: "empty file", args: []string{"--otel-file="}, bad: "nonempty path"},
		{name: "malformed URL with credentials", args: []string{"--otel-endpoint=https://user:secret-marker@bad%zz"}, bad: "absolute HTTP or HTTPS URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serve, serveErr := parseServe(append([]string{"--repo", "."}, tc.args...), io.Discard)
			run, runErr := parseRun(append([]string{"--repo", ".", "--task", "codex:test"}, tc.args...), otelTestAdapters(), io.Discard)
			for _, cli := range []struct {
				name string
				opts otelOptions
				err  error
			}{{"serve", serve.otel, serveErr}, {"run", run.otel, runErr}} {
				if tc.bad != "" {
					if cli.err == nil || !strings.Contains(cli.err.Error(), tc.bad) || strings.Contains(cli.err.Error(), "secret-marker") {
						t.Errorf("%s error = %v, want %q with no credentials", cli.name, cli.err, tc.bad)
					}
					continue
				}
				var endpoint string
				if cli.opts.endpoint != nil {
					endpoint = cli.opts.endpoint.String()
				}
				if cli.err != nil || endpoint != tc.endpoint || cli.opts.file != tc.file || cli.opts.stdout != tc.stdout || cli.opts.content != tc.content {
					t.Errorf("%s options = %+v, error = %v", cli.name, cli.opts, cli.err)
				}
			}
		})
	}
}

func TestServeOTelFile(t *testing.T) {
	repo, _ := runDemo(t)
	path := filepath.Join(t.TempDir(), "traces.jsonl")
	signals := make(chan os.Signal, 1)
	ready := make(chan string, 1)
	done := make(chan struct{})
	var code int
	var stdout, stderr syncBuffer
	go func() {
		defer close(done)
		code = serveWithDeps([]string{"--repo", repo, "--addr", "127.0.0.1:0", "--otel-file", path},
			&stdout, &stderr, serveDeps{
				signals:  signals,
				adapters: otelTestAdapters(),
				ui:       fstest.MapFS{"index.html": {Data: []byte("<title>amase</title>")}},
				ready:    func(signIn string) { ready <- signIn },
			})
	}()
	t.Cleanup(func() {
		select {
		case signals <- os.Interrupt:
		default:
		}
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("serve did not stop")
		}
	})

	var signIn string
	select {
	case signIn = <-ready:
	case <-done:
		t.Fatalf("serve exited %d: %s", code, stderr.String())
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not start")
	}
	u, err := url.Parse(signIn)
	if err != nil {
		t.Fatal(err)
	}
	base, token := "http://"+u.Host, u.Query().Get("t")
	status, body := serveCall(t, base, token, http.MethodGet, "/api/state", nil)
	var state store.State
	if status != http.StatusOK || json.Unmarshal([]byte(body), &state) != nil || len(state.Repos) != 1 {
		t.Fatalf("state = %d %s", status, body)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := serveSubscribe(t, ctx, base, token)
	for id := range state.Repos {
		status, body := serveCall(t, base, token, http.MethodPost, "/api/tasks", map[string]string{
			"repo": id, "harness": "codex", "prompt": otelTestPrompt,
		})
		if status != http.StatusCreated {
			t.Fatalf("create = %d %s", status, body)
		}
	}
	serveAwait(t, events, event.TurnCompleted)
	signals <- os.Interrupt
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("serve shutdown blocked")
	}
	if code != exitOK || !strings.Contains(stdout.String(), "Ledger OK") || !strings.Contains(stderr.String(), "OTel traces: file") {
		t.Fatalf("exit %d\nstdout %s\nstderr %s", code, stdout.String(), stderr.String())
	}
	assertOTelFile(t, path)
}

func TestRunOTel(t *testing.T) {
	repo, _ := runDemo(t)
	path := filepath.Join(t.TempDir(), "traces.jsonl")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"file", []string{"--otel-file", path}},
		{"stdout", []string{"--otel-stdout"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"--repo", repo, "--task", "codex:" + otelTestPrompt}, tc.args...)
			if code := runWithDeps(args, &stdout, &stderr, runDeps{adapters: otelTestAdapters()}); code != exitOK {
				t.Fatalf("exit %d\nstdout %s\nstderr %s", code, &stdout, &stderr)
			}
			if !strings.Contains(stderr.String(), "OTel traces: "+tc.name) {
				t.Fatalf("missing start message: %s", &stderr)
			}
			if tc.name == "file" {
				assertOTelFile(t, path)
				return
			}
			if !strings.Contains(stderr.String(), "Ledger OK") {
				t.Fatalf("missing diagnostics: %s", &stderr)
			}
			// The prior subtest left a journal in this state directory. The
			// stdout run should still emit only its own turn and tool.
			assertOTelTrace(t, stdout.Bytes())
		})
	}
}

const (
	otelTestPrompt = "prompt-private-marker"
	otelTestInput  = "tool-argument-private-marker"
	otelTestOutput = "tool-result-private-marker"
)

func otelTestAdapters() map[runtime.Harness]runtime.Adapter {
	return map[runtime.Harness]runtime.Adapter{
		runtime.Codex: runFakeAdapter{harness: runtime.Codex, turn: func(_ context.Context, s *runFakeSession, _ string) error {
			s.emit(runtime.Event{Kind: runtime.ToolCall, Tool: "readFile", CallID: "otel-call", Input: json.RawMessage(`{"path":"` + otelTestInput + `"}`)})
			s.emit(runtime.Event{Kind: runtime.ToolResult, CallID: "otel-call", Text: otelTestOutput})
			s.emit(runtime.Event{Kind: runtime.UsageEvent, Usage: &runtime.Usage{
				MessageID: "otel-message", Input: 29, Output: 7, CacheRead: 11, CacheWrite: 3,
			}})
			s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusOK})
			return nil
		}},
	}
}

func assertOTelFile(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	assertOTelTrace(t, data)
}

type otelTestSpan struct {
	Name         string
	TraceID      string
	SpanID       string
	ParentSpanID string
	Attributes   []struct {
		Key   string
		Value struct {
			IntValue    string
			StringValue string
		}
	}
}

func assertOTelTrace(t *testing.T, data []byte) {
	t.Helper()
	for _, private := range []string{otelTestPrompt, otelTestInput, otelTestOutput} {
		if bytes.Contains(data, []byte(private)) {
			t.Fatalf("trace contains private content %q", private)
		}
	}
	var spans []otelTestSpan
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte{'\n'}) {
		var batch struct {
			ResourceSpans []struct {
				ScopeSpans []struct{ Spans []otelTestSpan }
			}
		}
		if err := json.Unmarshal(line, &batch); err != nil {
			t.Fatalf("invalid OTLP JSON line %q: %v", line, err)
		}
		for _, resource := range batch.ResourceSpans {
			for _, scope := range resource.ScopeSpans {
				spans = append(spans, scope.Spans...)
			}
		}
	}
	byOperation := make(map[string]otelTestSpan)
	for _, span := range spans {
		byOperation[span.attribute("gen_ai.operation.name")] = span
	}
	turn, tool := byOperation["invoke_agent"], byOperation["execute_tool"]
	if len(spans) != 2 || turn.Name != "invoke_agent codex" || tool.Name != "execute_tool readFile" ||
		turn.SpanID == "" || turn.TraceID == "" || tool.ParentSpanID != turn.SpanID || tool.TraceID != turn.TraceID {
		t.Fatalf("want one Codex turn and its child tool span, got %+v", spans)
	}
	for key, want := range map[string]string{
		"gen_ai.usage.input_tokens":             "40",
		"gen_ai.usage.output_tokens":            "7",
		"gen_ai.usage.cache_read.input_tokens":  "11",
		"gen_ai.usage.cache_write.input_tokens": "3",
	} {
		if got := turn.attribute(key); got != want {
			t.Errorf("turn %s = %q, want %q", key, got, want)
		}
	}
	if got := tool.attribute("gen_ai.tool.call.id"); got != "otel-call" {
		t.Errorf("tool call ID = %q", got)
	}
}

func (s otelTestSpan) attribute(key string) string {
	for _, attr := range s.Attributes {
		if attr.Key == key {
			return attr.Value.StringValue + attr.Value.IntValue
		}
	}
	return ""
}

func TestOTelFileFailFastOnServeAndRun(t *testing.T) {
	for _, tc := range []struct {
		name string
		path func(t *testing.T) string
	}{
		{
			name: "directory target",
			path: func(t *testing.T) string { return t.TempDir() },
		},
		{
			name: "missing parent directory",
			path: func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing", "traces.jsonl") },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"serve", "run"} {
				t.Run(mode, func(t *testing.T) {
					repo, _ := runDemo(t)
					badFile := tc.path(t)
					var stdout, stderr bytes.Buffer
					var code int
					switch mode {
					case "serve":
						code = serveWithDeps(
							[]string{"--repo", repo, "--addr", "127.0.0.1:0", "--otel-file", badFile},
							&stdout, &stderr,
							serveDeps{
								adapters: otelTestAdapters(),
								ui:       fstest.MapFS{"index.html": {Data: []byte("<title>amase</title>")}},
							},
						)
					case "run":
						code = runWithDeps(
							[]string{"--repo", repo, "--task", "codex:noop", "--otel-file", badFile},
							&stdout, &stderr,
							runDeps{adapters: otelTestAdapters()},
						)
					}
					if code != exitUsage || !strings.Contains(stderr.String(), "open telemetry file") {
						t.Fatalf("%s exit=%d want=%d\nstdout=%s\nstderr=%s", mode, code, exitUsage, stdout.String(), stderr.String())
					}

					// The failed startup must have closed the daemon so the state lock is free.
					second, err := newDaemon(daemonOptions{})
					if err != nil {
						t.Fatalf("%s leaked daemon lock after otel-file failure: %v", mode, err)
					}
					if got := second.Store.State().Daemon.PrevShutdown; got != event.ShutdownClean {
						t.Errorf("second daemon prev_shutdown = %q, want %q", got, event.ShutdownClean)
					}
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if err := second.Close(ctx); err != nil {
						t.Fatal(err)
					}
				})
			}
		})
	}
}

func TestOTelOpenDaemonExporterErrorReleasesLock(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts otelOptions
		want string
	}{
		{
			name: "exporter factory error",
			opts: otelOptions{
				newExporter: func(io.Writer) (telemetry.Exporter, string, error) {
					return nil, "", errors.New("boom exporter")
				},
			},
			want: "boom exporter",
		},
		{
			name: "nil exporter",
			opts: otelOptions{
				newExporter: func(io.Writer) (telemetry.Exporter, string, error) {
					return nil, "custom", nil
				},
			},
			want: "OTel exporter was not constructed",
		},
		{
			name: "nil stdout writer",
			opts: otelOptions{stdout: true},
			want: "OTel stdout writer is nil",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AMASE_HOME", filepath.Join(t.TempDir(), "state"))
			var out io.Writer
			var stderr bytes.Buffer
			d, err := tc.opts.openDaemon(daemonOptions{}, &out, &stderr, func(string, ...any) {})
			if d != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = d.Close(ctx)
				cancel()
				t.Fatalf("expected nil daemon on exporter construction error")
			}
			if !errors.Is(err, errOTelStartup) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want errOTelStartup wrapping %q", err, tc.want)
			}

			second, err := newDaemon(daemonOptions{})
			if err != nil {
				t.Fatalf("second daemon after exporter error failed (lock leaked?): %v", err)
			}
			if got := second.Store.State().Daemon.PrevShutdown; got != event.ShutdownClean {
				t.Errorf("second daemon prev_shutdown = %q, want %q", got, event.ShutdownClean)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := second.Close(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
