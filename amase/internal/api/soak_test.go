package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/store"
)

func TestSSERaceSoak(t *testing.T) {
	const (
		clientCount   = 8
		producerCount = 4
		perProducer   = 500
		appendTotal   = producerCount * perProducer
		wantLastSeq   = uint64(1 + appendTotal) // seq 1 is DaemonStarted
	)

	s, _, err := store.Open(store.Options{
		Layout:  paths.Layout{Root: t.TempDir()},
		Version: "0.1.0-soak",
		NoFsync: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	}()

	srv := httptest.NewUnstartedServer(nil)
	h, err := New(Options{
		Store:   s,
		Token:   testToken,
		Addr:    srv.Listener.Addr().String(),
		Version: "0.1.0-soak",
		Ping:    25 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.Start()
	defer srv.Close()

	soakCtx, cancelSoak := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancelSoak()

	ready := make(chan struct{}, clientCount)
	errCh := make(chan error, clientCount+producerCount)
	var clientWG sync.WaitGroup

	for c := 0; c < clientCount; c++ {
		clientWG.Add(1)
		go func(clientID int) {
			defer clientWG.Done()
			ctx, cancel := context.WithCancel(soakCtx)
			defer cancel()

			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
			if err != nil {
				errCh <- fmt.Errorf("client %d NewRequest: %w", clientID, err)
				return
			}
			req.Header.Set("Authorization", "Bearer "+testToken)
			resp, err := srv.Client().Do(req)
			if err != nil {
				errCh <- fmt.Errorf("client %d Do: %w", clientID, err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errCh <- fmt.Errorf("client %d status %d, want 200", clientID, resp.StatusCode)
				return
			}

			r := bufio.NewReaderSize(resp.Body, 64<<10)
			hello, err := readNextSSEFrame(r)
			if err != nil {
				errCh <- fmt.Errorf("client %d hello: %w", clientID, err)
				return
			}
			if !strings.HasPrefix(hello, "event: hello\n") {
				errCh <- fmt.Errorf("client %d first frame = %q, want hello", clientID, hello)
				return
			}
			ready <- struct{}{}

			var wantSeq uint64 = 1
			for wantSeq <= wantLastSeq {
				frame, err := readNextSSEFrame(r)
				if err != nil {
					errCh <- fmt.Errorf("client %d at seq %d: %w", clientID, wantSeq, err)
					return
				}
				if strings.HasPrefix(frame, ": ping") {
					continue
				}
				gotSeq, err := parseSSEFrameSeq(frame)
				if err != nil {
					errCh <- fmt.Errorf("client %d bad frame at seq %d (%q): %w", clientID, wantSeq, frame, err)
					return
				}
				if gotSeq != wantSeq {
					errCh <- fmt.Errorf("client %d seq = %d, want %d (gap or out-of-order)", clientID, gotSeq, wantSeq)
					return
				}
				wantSeq++
			}
		}(c)
	}

	for c := 0; c < clientCount; c++ {
		select {
		case <-ready:
		case err := <-errCh:
			t.Fatal(err)
		case <-soakCtx.Done():
			t.Fatalf("timed out waiting for %d SSE clients to connect", clientCount)
		}
	}

	var prodWG sync.WaitGroup
	for p := 0; p < producerCount; p++ {
		prodWG.Add(1)
		go func(pid int) {
			defer prodWG.Done()
			for i := 0; i < perProducer; i++ {
				var env event.Envelope
				if i%2 == 0 {
					env = event.MustNew(event.TurnStarted, event.TurnStartedData{
						Prompt: fmt.Sprintf("p%d-%d", pid, i),
					}).With("0123456789ab", fmt.Sprintf("tsk_%d", pid), fmt.Sprintf("ses_%d", pid), i+1)
				} else {
					env = event.MustNew(event.AssistantText, event.AssistantTextData{
						Text: fmt.Sprintf("msg-%d-%d", pid, i),
					}).With("0123456789ab", fmt.Sprintf("tsk_%d", pid), fmt.Sprintf("ses_%d", pid), i+1)
				}
				if !s.Emit(env) {
					errCh <- fmt.Errorf("producer %d event %d dropped by store", pid, i)
					return
				}
			}
		}(p)
	}

	prodWG.Wait()
	clientWG.Wait()
	close(errCh)

	for err := range errCh {
		t.Error(err)
	}
	if t.Failed() {
		return
	}

	if got := s.LastSeq(); got != wantLastSeq {
		t.Fatalf("store LastSeq = %d, want %d", got, wantLastSeq)
	}
	st := s.Stats()
	if st.DroppedLow != 0 || st.OverflowCritical != 0 || st.WriteErrors != 0 {
		t.Fatalf("unexpected store drops/errors: %+v", st)
	}
}

func readNextSSEFrame(r *bufio.Reader) (string, error) {
	var b strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return "", err
		}
		b.WriteString(line)
		if line == "\n" {
			return b.String(), nil
		}
	}
}

func parseSSEFrameSeq(frame string) (uint64, error) {
	var idLine, eventLine, dataLine string
	for _, line := range strings.Split(strings.TrimSuffix(frame, "\n\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "id: "):
			idLine = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			eventLine = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			dataLine = strings.TrimPrefix(line, "data: ")
		}
	}
	if eventLine != "amase" {
		return 0, fmt.Errorf("event = %q, want amase", eventLine)
	}
	idSeq, err := strconv.ParseUint(idLine, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid id %q: %w", idLine, err)
	}
	var payload struct {
		Seq  uint64     `json:"seq"`
		Type event.Type `json:"type"`
	}
	if err := json.Unmarshal([]byte(dataLine), &payload); err != nil {
		return 0, fmt.Errorf("invalid data JSON: %w", err)
	}
	if payload.Seq != idSeq {
		return 0, fmt.Errorf("payload seq %d != id %d", payload.Seq, idSeq)
	}
	if payload.Type == "" {
		return 0, fmt.Errorf("empty event type at seq %d", idSeq)
	}
	return idSeq, nil
}
