package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/store"
)

func TestSSEFramesByteExactAndGolden(t *testing.T) {
	src := newFakeSource()
	ts := time.Date(2026, 11, 29, 10, 0, 0, 123456789, time.UTC)
	rawData := json.RawMessage("{\n  \"call_id\": \"c1\",\n  \"verdict\": \"allow\",\n  \"z_preserve_order\": 1\n}")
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

	ctx, cancel := context.WithCancel(context.Background())
	req := newAuthedGet("/api/events").WithContext(ctx)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(w, req)
	}()

	// Wait briefly for at least one ping after the initial frames.
	time.Sleep(60 * time.Millisecond)
	cancel()
	<-done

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
		`data: {"seq":2,"ts":"2026-11-29T10:00:00.123456789Z","hash":"fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210","type":"PolicyDecided","repo":"r1","task":"t1","session":"s1","turn":3,"data":{"call_id":"c1","verdict":"allow","z_preserve_order":1}}` + "\n\n"

	got := w.Body.String()
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("SSE stream mismatch\n--- got ---\n%s\n--- want prefix ---\n%s", got, wantPrefix)
	}
	if !strings.Contains(got[len(wantPrefix):], ": ping\n\n") {
		t.Errorf("expected keep-alive ping frame after initial events, got %q", got[len(wantPrefix):])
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
		ctx, cancel := context.WithCancel(context.Background())
		req := newAuthedGet(target).WithContext(ctx)
		if lastEventID != "" {
			req.Header.Set("Last-Event-ID", lastEventID)
		}
		w := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.ServeHTTP(w, req)
		}()
		time.Sleep(15 * time.Millisecond)
		cancel()
		<-done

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

	for _, bad := range []struct {
		target string
		header string
	}{
		{"/api/events?from=abc", ""},
		{"/api/events?from=-1", ""},
		{"/api/events?from=", ""},
		{"/api/events", "not-a-number"},
		{"/api/events", "-5"},
	} {
		req := newAuthedGet(bad.target)
		if bad.header != "" {
			req.Header.Set("Last-Event-ID", bad.header)
		}
		w := doReq(t, h, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s (Last-Event-ID=%q) = %d, want 400", bad.target, bad.header, w.Code)
		}
	}
}

func TestSSERealStoreEndToEndAndNoGoroutineLeak(t *testing.T) {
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

	srv := httptest.NewUnstartedServer(nil)
	h, err := New(Options{
		Store:   s,
		Token:   testToken,
		Addr:    srv.Listener.Addr().String(),
		Version: "0.1.0-test",
		Ping:    20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.Start()
	defer srv.Close()

	if !s.Emit(event.MustNew(event.RepoRegistered, event.RepoRegisteredData{RepoID: "0123456789ab", Path: "/tmp/demo"})) {
		t.Fatal("emit RepoRegistered dropped")
	}

	baseGoroutines := runtime.NumGoroutine()

	// Connect SSE client from 0, read DaemonStarted + RepoRegistered, then emit a live event.
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("SSE status %d", resp.StatusCode)
	}

	reader := bufio.NewReader(resp.Body)
	readFrames := func(wantCount int) []string {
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

	initial := readFrames(3) // hello + DaemonStarted + RepoRegistered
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
	live := readFrames(1)
	if !strings.Contains(live[0], "id: 3\n") || !strings.Contains(live[0], `"type":"TaskCreated"`) {
		t.Fatalf("live frame = %q", live[0])
	}
	resp.Body.Close()

	// Resume from Last-Event-ID: 2 should replay only seq 3.
	req2, err := http.NewRequest(http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req2.Header.Set("Authorization", "Bearer "+testToken)
	req2.Header.Set("Last-Event-ID", "2")
	resp2, err := srv.Client().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	reader = bufio.NewReader(resp2.Body)
	resumed := readFrames(2) // hello + seq 3
	resp2.Body.Close()
	if !strings.Contains(resumed[1], "id: 3\n") || !strings.Contains(resumed[1], `"task_id":"tsk_live"`) {
		t.Fatalf("resumed frame = %q", resumed[1])
	}

	// Allow HTTP handler + store subscriber goroutines to exit after disconnect.
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseGoroutines+2 && time.Now().Before(deadline) {
		runtime.Gosched()
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > baseGoroutines+2 {
		t.Errorf("possible goroutine leak: before=%d after=%d", baseGoroutines, got)
	}
}
