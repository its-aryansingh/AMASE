package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

var _ Source = (*store.Store)(nil)

const (
	testToken = "Test-boot_token-0123456789abcdef"
	testAddr  = "127.0.0.1:7337"
	testHost  = "127.0.0.1:7337"
)

type fakeSource struct {
	mu       sync.Mutex
	state    store.State
	lastSeq  uint64
	events   []store.Committed
	subChs   []chan store.Committed
	subFroms []uint64
	cancels  atomic.Int64
}

func newFakeSource() *fakeSource {
	return &fakeSource{
		state: store.State{
			Repos:     map[string]string{},
			Tasks:     map[string]*store.Task{},
			Approvals: map[string]*store.Approval{},
		},
	}
}

func (f *fakeSource) State() store.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *fakeSource) LastSeq() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastSeq
}

func (f *fakeSource) Subscribe(fromSeq uint64) (<-chan store.Committed, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan store.Committed, 64)
	for _, c := range f.events {
		if c.Seq > fromSeq {
			ch <- c
		}
	}
	f.subChs = append(f.subChs, ch)
	f.subFroms = append(f.subFroms, fromSeq)

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			f.cancels.Add(1)
			f.mu.Lock()
			for i, existing := range f.subChs {
				if existing == ch {
					f.subChs = append(f.subChs[:i], f.subChs[i+1:]...)
					close(ch)
					break
				}
			}
			f.mu.Unlock()
		})
	}
	return ch, cancel
}

func (f *fakeSource) push(c store.Committed) {
	f.mu.Lock()
	f.events = append(f.events, c)
	if c.Seq > f.lastSeq {
		f.lastSeq = c.Seq
	}
	chs := append([]chan store.Committed(nil), f.subChs...)
	f.mu.Unlock()
	for _, ch := range chs {
		ch <- c
	}
}

type fakeCommands struct {
	createFn    func(ctx context.Context, r CreateTask) (string, error)
	compareFn   func(ctx context.Context, r CompareTask) (CompareResult, error)
	sendTurnFn  func(ctx context.Context, taskID, prompt string) (int, error)
	interruptFn func(ctx context.Context, taskID string) error
	decideFn    func(ctx context.Context, approvalID, decision, reason string) error
	diffFn      func(ctx context.Context, taskID string, turn int) (string, error)
	rewindFn    func(ctx context.Context, taskID string, toTurn int) (event.RewindPerformedData, error)
}

func (f *fakeCommands) Compare(ctx context.Context, r CompareTask) (CompareResult, error) {
	if f.compareFn == nil {
		return CompareResult{}, Error{Status: http.StatusServiceUnavailable, Code: "not_ready"}
	}
	return f.compareFn(ctx, r)
}

func (f *fakeCommands) CreateTask(ctx context.Context, r CreateTask) (string, error) {
	if f.createFn != nil {
		return f.createFn(ctx, r)
	}
	return "tsk_1", nil
}

func (f *fakeCommands) SendTurn(ctx context.Context, taskID, prompt string) (int, error) {
	if f.sendTurnFn != nil {
		return f.sendTurnFn(ctx, taskID, prompt)
	}
	return 1, nil
}

func (f *fakeCommands) Interrupt(ctx context.Context, taskID string) error {
	if f.interruptFn != nil {
		return f.interruptFn(ctx, taskID)
	}
	return nil
}

func (f *fakeCommands) Decide(ctx context.Context, approvalID, decision, reason string) error {
	if f.decideFn != nil {
		return f.decideFn(ctx, approvalID, decision, reason)
	}
	return nil
}

func (f *fakeCommands) Diff(ctx context.Context, taskID string, turn int) (string, error) {
	if f.diffFn != nil {
		return f.diffFn(ctx, taskID, turn)
	}
	return "", nil
}

func (f *fakeCommands) Rewind(ctx context.Context, taskID string, toTurn int) (event.RewindPerformedData, error) {
	if f.rewindFn != nil {
		return f.rewindFn(ctx, taskID, toTurn)
	}
	return event.RewindPerformedData{}, nil
}

func newTestHandler(t *testing.T, opts Options) http.Handler {
	t.Helper()
	if opts.Store == nil {
		opts.Store = newFakeSource()
	}
	if opts.Token == "" {
		opts.Token = testToken
	}
	if opts.Addr == "" {
		opts.Addr = testAddr
	}
	if opts.Ping == 0 {
		opts.Ping = 20 * time.Millisecond
	}
	h, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return h
}

func doReq(t *testing.T, h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	assertNoCORSAndSecurityHeaders(t, w.Result(), req.URL.Path)
	return w
}

func newAuthedJSONPost(target string, body []byte) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "http://"+testHost+target, bytes.NewReader(body))
	req.Host = testHost
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AMASE-CSRF", "1")
	return req
}

func newAuthedGet(target string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "http://"+testHost+target, nil)
	req.Host = testHost
	req.Header.Set("Authorization", "Bearer "+testToken)
	return req
}

func assertNoCORSAndSecurityHeaders(t *testing.T, resp *http.Response, path string) {
	t.Helper()
	for name := range resp.Header {
		if strings.HasPrefix(strings.ToLower(name), "access-control-") {
			t.Errorf("unexpected CORS header %s on %s", name, path)
		}
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := resp.Header.Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer", got)
	}
	if got := resp.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, want DENY", got)
	}
	if path == "/api" || strings.HasPrefix(path, "/api/") {
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control on %s = %q, want no-store", path, got)
		}
	}
}

func decodeErrResp(t *testing.T, body io.Reader) (code, msg string) {
	t.Helper()
	var env errorEnvelope
	if err := json.NewDecoder(body).Decode(&env); err != nil {
		t.Fatalf("decode error JSON: %v", err)
	}
	return env.Error.Code, env.Error.Message
}

func sampleUIFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    {Data: []byte(`<!doctype html><html><body>ok</body></html>`)},
		"assets/app.js": {Data: []byte(`console.log("ok");`)},
		"styles/a.css":  {Data: []byte(`body{color:#000}`)},
	}
}
