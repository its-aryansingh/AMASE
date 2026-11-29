package telemetry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOTLPHTTPExporter(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNoContent, http.StatusTemporaryRedirect, http.StatusBadRequest, http.StatusServiceUnavailable} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			type request struct {
				method, path, contentType string
				body                      []byte
			}
			got := make(chan request, 1)
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				if r.URL.Path == "/redirected" {
					w.WriteHeader(http.StatusOK)
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request body: %v", err)
				}
				select {
				case got <- request{r.Method, r.URL.Path, r.Header.Get("Content-Type"), body}:
				default:
				}
				w.Header().Set("Location", "/redirected")
				w.WriteHeader(status)
				if status >= 300 {
					_, _ = io.WriteString(w, "collector body prefix "+strings.Repeat("a", 1200)+"outside prefix")
				}
			}))
			defer server.Close()
			var client *http.Client
			if status != http.StatusOK {
				client = server.Client()
			}
			ex := NewOTLPHTTP(server.URL+"/base/", client)
			spans := build(NewBuilder(Options{}), traceFixture())
			err := ex.Export(t.Context(), spans)
			if status < 300 {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), strconv.Itoa(status)) || !strings.Contains(err.Error(), "response body omitted") || strings.Contains(err.Error(), "collector body prefix") || strings.Contains(err.Error(), "outside prefix") {
					t.Fatalf("invalid response error: %v", err)
				}
			}
			if err := ex.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			if count.Load() != 1 {
				t.Fatalf("got %d requests, want 1", count.Load())
			}
			r := <-got
			if r.method != http.MethodPost || r.path != "/base/v1/traces" || r.contentType != "application/json" {
				t.Fatalf("invalid request metadata: %s %s %s", r.method, r.path, r.contentType)
			}
			checkTraceSchema(t, r.body, 2)
		})
	}
}

func TestFileExporter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traces.ndjson")
	spans := build(NewBuilder(Options{}), traceFixture())
	for _, s := range spans {
		ex, err := NewFile(path)
		if err != nil {
			t.Fatal(err)
		}
		exportErr := ex.Export(t.Context(), []Span{s})
		closeErr := ex.Close(t.Context())
		if err := errors.Join(exportErr, closeErr); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(data, []byte{'\n'})
	if len(lines) != 3 || len(lines[2]) != 0 {
		t.Fatalf("want two newline-terminated requests, got %q", data)
	}
	for _, line := range lines[:2] {
		checkTraceSchema(t, line, 1)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestStdoutExporter(t *testing.T) {
	var buf bytes.Buffer
	ex := NewStdout(&buf)
	spans := build(NewBuilder(Options{Content: true}), traceFixture())
	if err := ex.Export(t.Context(), spans); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(buf.Bytes(), []byte(toolInput)) {
		t.Fatal("direct Export call opted in to content")
	}
	if got := bytes.Count(buf.Bytes(), []byte{'\n'}); got != 1 {
		t.Fatalf("got %d lines, want 1", got)
	}
	checkTraceSchema(t, buf.Bytes(), 2)
	if err := ex.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := ex.Export(t.Context(), spans); !errors.Is(err, os.ErrClosed) {
		t.Errorf("export after close: %v", err)
	}
	if err := NewStdout(shortWriter{}).Export(t.Context(), spans); !errors.Is(err, io.ErrShortWrite) {
		t.Errorf("short write: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := NewStdout(&buf).Export(ctx, spans); !errors.Is(err, context.Canceled) {
		t.Errorf("export with canceled context: %v", err)
	}
}

func TestOTLPHTTPNon2xxContentCapture(t *testing.T) {
	spans := build(NewBuilder(Options{}), traceFixture())
	for _, tc := range []struct {
		name    string
		content bool
	}{
		{name: "content off omits body", content: false},
		{name: "content on keeps bounded prefix", content: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, status := range []int{http.StatusTemporaryRedirect, http.StatusBadRequest, http.StatusServiceUnavailable} {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Location", "/redirected")
					w.WriteHeader(status)
					_, _ = io.WriteString(w, "collector body prefix "+strings.Repeat("a", 1200)+"outside prefix")
				}))
				ex := NewOTLPHTTP(server.URL, server.Client()).(*httpExporter)
				err := ex.export(t.Context(), Options{Content: tc.content}, spans)
				server.Close()
				if err == nil || !strings.Contains(err.Error(), strconv.Itoa(status)) {
					t.Fatalf("status %d err = %v", status, err)
				}
				if tc.content {
					if !strings.Contains(err.Error(), "collector body prefix") || strings.Contains(err.Error(), "outside prefix") {
						t.Fatalf("content=true err = %v", err)
					}
				} else {
					if !strings.Contains(err.Error(), "response body omitted") || strings.Contains(err.Error(), "collector body prefix") || strings.Contains(err.Error(), "outside prefix") {
						t.Fatalf("content=false err = %v", err)
					}
				}
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type leakyTimeoutError struct {
	msg string
	err error
}

func (e leakyTimeoutError) Error() string { return e.msg }
func (e leakyTimeoutError) Unwrap() error { return e.err }
func (e leakyTimeoutError) Timeout() bool { return true }

func TestOTLPHTTPErrorRedaction(t *testing.T) {
	spans := build(NewBuilder(Options{}), traceFixture())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	for _, tc := range []struct {
		name      string
		endpoint  string
		client    *http.Client
		wantURL   string
		checkType func(t *testing.T, err error)
	}{
		{
			name:     "timeout error preserves classification and scrubs inner URL",
			endpoint: "https://alice:supersecret@127.0.0.1:4318/otlp?api_key=tok_secret&env=prod#frag",
			wantURL:  "https://127.0.0.1:4318/otlp/v1/traces",
			client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return nil, &url.Error{
					Op:  "Post",
					URL: r.URL.Redacted(),
					Err: leakyTimeoutError{
						msg: fmt.Sprintf("dial %s failed", r.URL.String()),
						err: context.DeadlineExceeded,
					},
				}
			})},
			checkType: func(t *testing.T, err error) {
				t.Helper()
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("lost DeadlineExceeded classification: %v", err)
				}
				var ue *url.Error
				if !errors.As(err, &ue) || !ue.Timeout() {
					t.Fatalf("lost url.Error timeout classification: %v", err)
				}
			},
		},
		{
			name:     "dial error preserves net.OpError classification",
			endpoint: "http://alice:supersecret@" + closedAddr + "/base?api_key=tok_secret&env=prod#frag",
			wantURL:  "http://" + closedAddr + "/base/v1/traces",
			checkType: func(t *testing.T, err error) {
				t.Helper()
				var opErr *net.OpError
				if !errors.As(err, &opErr) {
					t.Fatalf("lost *net.OpError classification: %v", err)
				}
			},
		},
		{
			name:     "invalid URL preserves url.Error without leaking credentials or query",
			endpoint: "https://alice:supersecret@127.0.0.1:4318/bad%zz?api_key=tok_secret#frag",
			wantURL:  "[invalid URL]",
			checkType: func(t *testing.T, err error) {
				t.Helper()
				var ue *url.Error
				if !errors.As(err, &ue) {
					t.Fatalf("lost *url.Error classification: %v", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ex := NewOTLPHTTP(tc.endpoint, tc.client)
			err := ex.Export(t.Context(), spans)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			tc.checkType(t, err)
			var ue *url.Error
			if !errors.As(err, &ue) {
				t.Fatalf("expected *url.Error in chain: %v", err)
			}
			if ue.URL != tc.wantURL {
				t.Fatalf("url.Error.URL = %q, want %q", ue.URL, tc.wantURL)
			}
			for _, secret := range []string{"alice", "supersecret", "xxxxx", "api_key", "tok_secret", "env=prod", "frag"} {
				if strings.Contains(err.Error(), secret) || strings.Contains(ue.URL, secret) {
					t.Errorf("error leaked %q: %v", secret, err)
				}
			}
		})
	}
}

func TestOTLPHTTPPartialSuccess(t *testing.T) {
	spans := build(NewBuilder(Options{}), traceFixture())
	for _, tc := range []struct {
		name         string
		content      bool
		body         string
		wantErr      bool
		wantRejected int64
		wantMessage  string
		wantSubstr   string
		forbidSubstr string
	}{
		{
			name:         "camelCase rejectedSpans number omits errorMessage when content off",
			body:         `{"partialSuccess":{"rejectedSpans":2,"errorMessage":"secret prompt leaked"}}`,
			wantErr:      true,
			wantRejected: 2,
			forbidSubstr: "secret prompt leaked",
		},
		{
			name:         "camelCase rejectedSpans string keeps errorMessage when content on",
			content:      true,
			body:         `{"partialSuccess":{"rejectedSpans":"3","errorMessage":"bad span attr"}}`,
			wantErr:      true,
			wantRejected: 3,
			wantMessage:  "bad span attr",
		},
		{
			name:         "snake_case partial_success",
			body:         `{"partial_success":{"rejected_spans":4,"error_message":"snake secret message"}}`,
			wantErr:      true,
			wantRejected: 4,
			forbidSubstr: "snake secret message",
		},
		{
			name: "zero rejectedSpans succeeds",
			body: `{"partialSuccess":{"rejectedSpans":0,"errorMessage":"ok"}}`,
		},
		{
			name: "empty JSON object succeeds",
			body: `{}`,
		},
		{
			name:         "invalid JSON omits raw body when content off",
			body:         `<html>secret upstream error</html>`,
			wantErr:      true,
			wantSubstr:   "invalid JSON response",
			forbidSubstr: "secret upstream error",
		},
		{
			name:       "oversized acknowledgment is bounded",
			body:       strings.Repeat(" ", maxAckBody+32),
			wantErr:    true,
			wantSubstr: "exceeded",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()

			ex := NewOTLPHTTP(server.URL, server.Client()).(*httpExporter)
			err := ex.export(t.Context(), Options{Content: tc.content}, spans)
			if count.Load() != 1 {
				t.Fatalf("got %d requests, want 1 (no retries)", count.Load())
			}
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if tc.wantRejected > 0 {
				var ps *PartialSuccessError
				if !errors.As(err, &ps) || ps.RejectedSpans != tc.wantRejected || ps.Message != tc.wantMessage {
					t.Fatalf("got partial=%+v (err=%v), want rejected=%d message=%q", ps, err, tc.wantRejected, tc.wantMessage)
				}
			}
			if tc.wantSubstr != "" && !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Errorf("error %q missing %q", err.Error(), tc.wantSubstr)
			}
			if tc.forbidSubstr != "" && strings.Contains(err.Error(), tc.forbidSubstr) {
				t.Errorf("error %q leaked %q", err.Error(), tc.forbidSubstr)
			}
		})
	}
}
