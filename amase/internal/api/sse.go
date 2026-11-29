package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

type helloPayload struct {
	LastSeq uint64 `json:"last_seq"`
	Version string `json:"version"`
}

type wireEventMetadata struct {
	Seq     uint64     `json:"seq"`
	TS      string     `json:"ts"`
	Hash    string     `json:"hash"`
	Type    event.Type `json:"type"`
	Repo    string     `json:"repo,omitempty"`
	Task    string     `json:"task,omitempty"`
	Session string     `json:"session,omitempty"`
	Turn    int        `json:"turn,omitempty"`
}

func parseResumeSeq(r *http.Request) (uint64, bool) {
	values, present := r.Header[http.CanonicalHeaderKey("Last-Event-ID")]
	if !present {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return 0, false
		}
		values, present = query["from"]
	}
	if !present {
		return 0, true
	}
	if len(values) != 1 {
		return 0, false
	}
	seq, err := strconv.ParseUint(values[0], 10, 64)
	return seq, err == nil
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
	if err := rc.Flush(); err != nil {
		return
	}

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
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

func writeSSEEvent(w io.Writer, rc *http.ResponseController, c store.Committed) error {
	data := c.Env.Data
	if len(data) == 0 {
		data = json.RawMessage("null")
	}
	if !json.Valid(data) {
		return nil
	}
	if bytes.ContainsAny(data, "\r\n") {
		data = bytes.ReplaceAll(bytes.ReplaceAll(data, []byte("\r"), nil), []byte("\n"), nil)
	}
	metadata, err := json.Marshal(wireEventMetadata{
		Seq:     c.Seq,
		TS:      c.TS.UTC().Format(time.RFC3339Nano),
		Hash:    c.Hash,
		Type:    c.Env.Type,
		Repo:    c.Env.Repo,
		Task:    c.Env.Task,
		Session: c.Env.Session,
		Turn:    c.Env.Turn,
	})
	if err != nil {
		return err
	}
	// Append the validated payload without changing its escapes or other JSON bytes.
	if _, err := fmt.Fprintf(w, "id: %d\nevent: amase\ndata: %s,\"data\":%s}\n\n", c.Seq, metadata[:len(metadata)-1], data); err != nil {
		return err
	}
	return rc.Flush()
}
