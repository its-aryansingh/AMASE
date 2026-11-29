package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

type helloPayload struct {
	LastSeq uint64 `json:"last_seq"`
	Version string `json:"version"`
}

type wireEvent struct {
	Seq     uint64          `json:"seq"`
	TS      string          `json:"ts"`
	Hash    string          `json:"hash"`
	Type    event.Type      `json:"type"`
	Repo    string          `json:"repo,omitempty"`
	Task    string          `json:"task,omitempty"`
	Session string          `json:"session,omitempty"`
	Turn    int             `json:"turn,omitempty"`
	Data    json.RawMessage `json:"data"`
}

func parseResumeSeq(r *http.Request) (uint64, bool) {
	if id := r.Header.Get("Last-Event-ID"); id != "" {
		seq, err := strconv.ParseUint(id, 10, 64)
		return seq, err == nil
	}
	if r.URL.Query().Has("from") {
		raw := r.URL.Query().Get("from")
		if raw == "" {
			return 0, false
		}
		seq, err := strconv.ParseUint(raw, 10, 64)
		return seq, err == nil
	}
	return 0, true
}

func (s *server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fromSeq, ok := parseResumeSeq(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid resume sequence")
		return
	}

	ch, cancel := s.store.Subscribe(fromSeq)
	defer cancel()

	lastSeq := s.store.LastSeq()
	helloBytes, err := json.Marshal(helloPayload{LastSeq: lastSeq, Version: s.version})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")

	rc := http.NewResponseController(w)
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprintf(w, "event: hello\ndata: %s\n\n", helloBytes); err != nil {
		return
	}
	_ = rc.Flush()

	ticker := time.NewTicker(s.ping)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case c, open := <-ch:
			if !open || r.Context().Err() != nil {
				return
			}
			if err := writeSSEEvent(w, rc, c); err != nil {
				return
			}
		case <-ticker.C:
			if r.Context().Err() != nil {
				return
			}
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func writeSSEEvent(w io.Writer, rc *http.ResponseController, c store.Committed) error {
	data := c.Env.Data
	if len(data) == 0 {
		data = json.RawMessage("null")
	}
	payload, err := json.Marshal(wireEvent{
		Seq:     c.Seq,
		TS:      c.TS.UTC().Format(time.RFC3339Nano),
		Hash:    c.Hash,
		Type:    c.Env.Type,
		Repo:    c.Env.Repo,
		Task:    c.Env.Task,
		Session: c.Env.Session,
		Turn:    c.Env.Turn,
		Data:    data,
	})
	if err != nil {
		// Skip an unmarshalable fake payload without tearing down the stream.
		return nil
	}
	if _, err := fmt.Fprintf(w, "id: %d\nevent: amase\ndata: %s\n\n", c.Seq, payload); err != nil {
		return err
	}
	_ = rc.Flush()
	return nil
}
