package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/store"
)

type sseRecorder struct {
	*httptest.ResponseRecorder
	writeErr   func(chunk string) error
	afterFlush func() error
}

func (w *sseRecorder) Write(p []byte) (int, error) {
	if w.writeErr != nil {
		if err := w.writeErr(string(p)); err != nil {
			return 0, err
		}
	}
	return w.ResponseRecorder.Write(p)
}

func (w *sseRecorder) WriteString(s string) (int, error) {
	if w.writeErr != nil {
		if err := w.writeErr(s); err != nil {
			return 0, err
		}
	}
	return w.ResponseRecorder.WriteString(s)
}

func (w *sseRecorder) FlushError() error {
	w.ResponseRecorder.Flush()
	if w.afterFlush != nil {
		return w.afterFlush()
	}
	return nil
}

func TestSSEFramesByteExactAndGolden(t *testing.T) {
	src := newFakeSource()
	ts := time.Date(2026, 11, 29, 10, 0, 0, 123456789, time.UTC)
	rawData := json.RawMessage("{\r\n  \"call_id\": \"c1\",\n  \"verdict\": \"allow\",\n  \"z_preserve_bytes\": \"<>&\\n\\r\\u0061\"\n}")
	src.events = []store.Committed{
		{
			Seq:  1,
			Hash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			TS:   ts,
			Env: event.Envelope{
				Type: event.DaemonStarted,
				Data: json.RawMessage(`{"version":"0.1.0","pid":12}`),
			},
		},
		{
			Seq:  2,
			Hash: "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
			TS:   ts,
			Env: event.Envelope{
				Type:    event.PolicyDecided,
				Repo:    "r1",
				Task:    "t1",
				Session: "s1",
				Turn:    3,
				Data:    rawData,
			},
		},
	}
	src.lastSeq = 2

	h := newTestHandler(t, Options{
		Store:   src,
		Version: "0.1.0-mvp",
		Ping:    25 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req := newAuthedGet("/api/events").WithContext(ctx)
	w := &sseRecorder{ResponseRecorder: httptest.NewRecorder()}
	w.afterFlush = func() error {
		body := w.Body.String()
		if strings.HasSuffix(body, ": ping\n\n") && strings.Contains(body, "id: 2\n") {
			cancel()
		}
		return nil
	}
	h.ServeHTTP(w, req)
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatal("stream did not flush replay and keep-alive frames")
	}

	resp := w.Result()
	assertNoCORSAndSecurityHeaders(t, resp, "/api/events")
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	if xab := resp.Header.Get("X-Accel-Buffering"); xab != "no" {
		t.Errorf("X-Accel-Buffering = %q", xab)
	}

	wantPrefix := "" +
		"event: hello\n" +
		`data: {"last_seq":2,"version":"0.1.0-mvp"}` + "\n\n" +
		"id: 1\n" +
		"event: amase\n" +
		`data: {"seq":1,"ts":"2026-11-29T10:00:00.123456789Z","hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","type":"DaemonStarted","data":{"version":"0.1.0","pid":12}}` + "\n\n" +
		"id: 2\n" +
		"event: amase\n" +
		`data: {"seq":2,"ts":"2026-11-29T10:00:00.123456789Z","hash":"fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210","type":"PolicyDecided","repo":"r1","task":"t1","session":"s1","turn":3,"data":{  "call_id": "c1",  "verdict": "allow",  "z_preserve_bytes": "<>&\n\r\u0061"}}` + "\n\n"

	got := w.Body.String()
	if strings.ReplaceAll(got, ": ping\n\n", "") != wantPrefix {
		t.Fatalf("SSE stream mismatch\n--- got ---\n%s\n--- want prefix ---\n%s", got, wantPrefix)
	}
	if !strings.HasSuffix(got, ": ping\n\n") {
		t.Errorf("expected keep-alive ping frame after initial events, got %q", got)
	}
	if src.cancels.Load() != 1 {
		t.Errorf("cancel count = %d, want 1", src.cancels.Load())
	}
}

func TestSSEResumePrecedenceAndValidation(t *testing.T) {
	src := newFakeSource()
	ts := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	for seq := uint64(1); seq <= 7; seq++ {
		src.events = append(src.events, store.Committed{
			Seq:  seq,
			Hash: strings.Repeat("a", 64),
			TS:   ts,
			Env:  event.MustNew(event.TurnStarted, event.TurnStartedData{Prompt: "p"}),
		})
	}
	src.lastSeq = 7

	h := newTestHandler(t, Options{Store: src, Ping: time.Hour})

	readIDs := func(target, lastEventID string) []string {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req := newAuthedGet(target).WithContext(ctx)
		if lastEventID != "" {
			req.Header.Set("Last-Event-ID", lastEventID)
		}
		w := &sseRecorder{ResponseRecorder: httptest.NewRecorder()}
		w.afterFlush = func() error {
			if strings.Contains(w.Body.String(), "id: 7\n") {
				cancel()
			}
			return nil
		}
		h.ServeHTTP(w, req)
		if ctx.Err() == context.DeadlineExceeded {
			t.Fatal("stream did not flush the final replay frame")
		}

		var ids []string
		for _, line := range strings.Split(w.Body.String(), "\n") {
			if strings.HasPrefix(line, "id: ") {
				ids = append(ids, strings.TrimPrefix(line, "id: "))
			}
		}
		return ids
	}

	if ids := readIDs("/api/events?from=5", ""); strings.Join(ids, ",") != "6,7" {
		t.Errorf("?from=5 got ids %v, want [6 7]", ids)
	}
	if ids := readIDs("/api/events?from=2", "5"); strings.Join(ids, ",") != "6,7" {
		t.Errorf("Last-Event-ID 5 with ?from=2 got ids %v, want [6 7]", ids)
	}
	if ids := readIDs("/api/events?from=%ZZ", "5"); strings.Join(ids, ",") != "6,7" {
		t.Errorf("Last-Event-ID 5 with malformed from got ids %v, want [6 7]", ids)
	}

	for _, bad := range []struct {
		target  string
		headers []string
	}{
		{"/api/events?from=abc", nil},
		{"/api/events?from=-1", nil},
		{"/api/events?from=+5", nil},
		{"/api/events?from=", nil},
		{"/api/events?from", nil},
		{"/api/events?from=%ZZ", nil},
		{"/api/events?from=2&from=5", nil},
		{"/api/events", []string{""}},
		{"/api/events?from=5", []string{""}},
		{"/api/events", []string{"not-a-number"}},
		{"/api/events", []string{"-5"}},
		{"/api/events", []string{"+5"}},
		{"/api/events", []string{"2", "5"}},
	} {
		req := newAuthedGet(bad.target)
		for _, header := range bad.headers {
			req.Header.Add("Last-Event-ID", header)
		}
		w := &sseRecorder{ResponseRecorder: httptest.NewRecorder(), afterFlush: func() error {
			return errors.New("unexpected stream for invalid cursor")
		}}
		h.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s (Last-Event-ID=%q) = %d, want 400", bad.target, bad.headers, w.Code)
		}
	}
}

func TestSSEWriteAndFlushErrorCancelsSubscription(t *testing.T) {
	for _, tc := range []struct {
		name, frame string
		withEvent   bool
		failWrite   bool
		ping        time.Duration
	}{
		{name: "hello flush", frame: "event: hello\n", ping: time.Hour},
		{name: "event flush", frame: "event: amase\n", withEvent: true, ping: time.Hour},
		{name: "ping flush", frame: ": ping\n\n", ping: time.Millisecond},
		{name: "hello write", frame: "event: hello\n", failWrite: true, ping: time.Hour},
		{name: "event write", frame: "event: amase\n", withEvent: true, failWrite: true, ping: time.Hour},
		{name: "ping write", frame: ": ping\n\n", failWrite: true, ping: time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := newFakeSource()
			if tc.withEvent {
				src.events = []store.Committed{{Seq: 1, Env: event.MustNew(event.TurnStarted, event.TurnStartedData{Prompt: "p"})}}
				src.lastSeq = 1
			}
			h := newTestHandler(t, Options{Store: src, Ping: tc.ping})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			failed := false
			w := &sseRecorder{ResponseRecorder: httptest.NewRecorder()}
			if tc.failWrite {
				w.writeErr = func(chunk string) error {
					if strings.Contains(chunk, tc.frame) {
						failed = true
						return errors.New("write failed")
					}
					return nil
				}
			} else {
				w.afterFlush = func() error {
					if strings.Contains(w.Body.String(), tc.frame) {
						failed = true
						return errors.New("flush failed")
					}
					return nil
				}
			}
			h.ServeHTTP(w, newAuthedGet("/api/events").WithContext(ctx))
			if !failed || ctx.Err() != nil || src.cancels.Load() != 1 {
				t.Fatalf("failed=%v, context error=%v, cancels=%d", failed, ctx.Err(), src.cancels.Load())
			}
		})
	}
}

type observedSSESub struct {
	events   <-chan store.Committed
	canceled chan struct{}
}

type observedSSEStore struct {
	*store.Store
	subs chan observedSSESub
}

func (s *observedSSEStore) Subscribe(fromSeq uint64) (<-chan store.Committed, func()) {
	events, cancel := s.Store.Subscribe(fromSeq)
	canceled := make(chan struct{})
	var once sync.Once
	wrappedCancel := func() {
		once.Do(func() {
			close(canceled)
		})
		cancel()
	}
	s.subs <- observedSSESub{events: events, canceled: canceled}
	return events, wrappedCancel
}

func awaitSSESub(t *testing.T, subs <-chan observedSSESub, timeout time.Duration) observedSSESub {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case sub := <-subs:
		return sub
	case <-timer.C:
		t.Fatal("timed out waiting for SSE Subscribe call")
		return observedSSESub{}
	}
}

func awaitSSEClosed(t *testing.T, label string, handlerDone <-chan struct{}, sub observedSSESub, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-handlerDone:
	case <-timer.C:
		t.Fatalf("%s: SSE handler did not return after disconnect", label)
	}

	select {
	case <-sub.canceled:
	case <-timer.C:
		t.Fatalf("%s: SSE subscription cancel was not called", label)
	}

	for {
		select {
		case _, ok := <-sub.events:
			if !ok {
				return
			}
		case <-timer.C:
			t.Fatalf("%s: SSE subscription channel did not close", label)
		}
	}
}

func TestSSERealStoreEndToEndAndSubscriptionClosure(t *testing.T) {
	s, _, err := store.Open(store.Options{
		Layout:  paths.Layout{Root: t.TempDir()},
		Version: "0.1.0-test",
		NoFsync: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Close(ctx)
	}()

	obs := &observedSSEStore{
		Store: s,
		subs:  make(chan observedSSESub, 4),
	}
	handlerDone := make(chan struct{}, 4)

	srv := httptest.NewUnstartedServer(nil)
	h, err := New(Options{
		Store:   obs,
		Token:   testToken,
		Addr:    srv.Listener.Addr().String(),
		Version: "0.1.0-test",
		Ping:    20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/events" {
			defer func() { handlerDone <- struct{}{} }()
		}
		h.ServeHTTP(w, r)
	})
	srv.Start()
	defer srv.Close()

	if !s.Emit(event.MustNew(event.RepoRegistered, event.RepoRegisteredData{RepoID: "0123456789ab", Path: "/tmp/demo"})) {
		t.Fatal("emit RepoRegistered dropped")
	}

	// Connect SSE client from 0, read DaemonStarted + RepoRegistered, then emit a live event.
	ctx1, cancel1 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel1()
	req, err := http.NewRequestWithContext(ctx1, http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status %d", resp.StatusCode)
	}
	sub1 := awaitSSESub(t, obs.subs, 2*time.Second)

	readFrames := func(reader *bufio.Reader, wantCount int) []string {
		var frames []string
		var cur strings.Builder
		for len(frames) < wantCount {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("read SSE: %v (got frames %v)", err, frames)
			}
			cur.WriteString(line)
			if line == "\n" {
				frame := cur.String()
				cur.Reset()
				if strings.HasPrefix(frame, ": ping") {
					continue
				}
				frames = append(frames, frame)
			}
		}
		return frames
	}

	reader := bufio.NewReader(resp.Body)
	initial := readFrames(reader, 3) // hello + DaemonStarted + RepoRegistered
	if !strings.HasPrefix(initial[0], "event: hello\n") {
		t.Fatalf("first frame = %q", initial[0])
	}
	if !strings.Contains(initial[1], `"type":"DaemonStarted"`) || !strings.Contains(initial[2], `"type":"RepoRegistered"`) {
		t.Fatalf("unexpected initial frames: %v", initial)
	}

	if !s.Emit(event.MustNew(event.TaskCreated, event.TaskCreatedData{
		TaskID: "tsk_live", RepoID: "0123456789ab", Harness: "claude", BaseRef: "HEAD", Prompt: "hello",
	}).With("0123456789ab", "tsk_live", "", 0)) {
		t.Fatal("emit TaskCreated dropped")
	}
	live := readFrames(reader, 1)
	if !strings.Contains(live[0], "id: 3\n") || !strings.Contains(live[0], `"type":"TaskCreated"`) {
		t.Fatalf("live frame = %q", live[0])
	}
	_ = resp.Body.Close()
	awaitSSEClosed(t, "initial", handlerDone, sub1, 2*time.Second)

	// Resume from Last-Event-ID: 2 should replay only seq 3.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	req2, err := http.NewRequestWithContext(ctx2, http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req2.Header.Set("Authorization", "Bearer "+testToken)
	req2.Header.Set("Last-Event-ID", "2")
	resp2, err := srv.Client().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("resumed SSE status %d", resp2.StatusCode)
	}
	sub2 := awaitSSESub(t, obs.subs, 2*time.Second)
	reader2 := bufio.NewReader(resp2.Body)
	resumed := readFrames(reader2, 2) // hello + seq 3
	if !strings.Contains(resumed[1], "id: 3\n") || !strings.Contains(resumed[1], `"task_id":"tsk_live"`) {
		t.Fatalf("resumed frame = %q", resumed[1])
	}
	_ = resp2.Body.Close()
	awaitSSEClosed(t, "resumed", handlerDone, sub2, 2*time.Second)
}
