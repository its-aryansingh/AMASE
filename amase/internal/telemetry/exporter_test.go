package telemetry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
				if err == nil || !strings.Contains(err.Error(), strconv.Itoa(status)) || !strings.Contains(err.Error(), "collector body prefix") || strings.Contains(err.Error(), "outside prefix") {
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
