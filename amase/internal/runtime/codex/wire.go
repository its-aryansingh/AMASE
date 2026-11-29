package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
)

type frame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("%s (%d)", e.Message, e.Code)
}

func (f frame) valid() bool {
	if len(f.ID) != 0 {
		// Unmarshal has checked the JSON syntax. IDs are strings or numbers.
		first := f.ID[0]
		if first != '"' && first != '-' && (first < '0' || first > '9') {
			return false
		}
	}
	if f.Method != "" {
		return f.Result == nil && f.Error == nil
	}
	return f.ID != nil && (f.Result != nil) != (f.Error != nil)
}

type readResult struct {
	frame frame
	err   error
}

func readFrames(r io.Reader, out chan<- readResult, done <-chan struct{}, malformed *atomic.Uint64, log *slog.Logger) {
	reader := bufio.NewReader(r)
	for {
		select {
		case <-done:
			return
		default:
		}
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			var f frame
			if json.Unmarshal(line, &f) != nil || !f.valid() {
				malformed.Add(1)
				log.Debug("codex: skipped malformed app-server frame", "bytes", len(line))
			} else {
				select {
				case out <- readResult{frame: f}:
				case <-done:
					return
				}
			}
		}
		if err != nil {
			select {
			case out <- readResult{err: err}:
			case <-done:
			}
			return
		}
	}
}

type requestFrame struct {
	ID     int    `json:"id,omitempty"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type writer struct {
	mu     sync.Mutex
	w      io.Writer
	err    error
	failed chan error
}

func (w *writer) request(id int, method string, params any) error {
	line, err := json.Marshal(requestFrame{ID: id, Method: method, Params: params})
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writeLine(line)
}

func (w *writer) reply(ctx context.Context, id json.RawMessage, accept bool) error {
	return w.replyPending(ctx, id, accept, nil)
}

func (w *writer) replyPending(ctx context.Context, id json.RawMessage, accept bool, resolved *atomic.Bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if resolved != nil && resolved.Load() {
		return nil
	}
	// A gate can return Allow after cancellation or while another write is
	// draining. Check cancellation at the point we commit the response.
	result := `,"result":{"decision":"decline"}}`
	if accept && ctx.Err() == nil {
		result = `,"result":{"decision":"accept"}}`
	}
	return w.writeLine(responseLine(id, result))
}

func (w *writer) unsupported(id json.RawMessage, method string) error {
	payload, err := json.Marshal(rpcError{Code: -32601, Message: "amase: " + method + " is not supported"})
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writeLine(responseLine(id, `,"error":`+string(payload)+`}`))
}

func responseLine(id json.RawMessage, tail string) []byte {
	// Marshal would re-escape some JSON strings. Keep the exact server ID.
	return append(append([]byte(`{"id":`), id...), tail...)
}

// writeLine runs under mu. A broken or partial write poisons the stream:
// resending a decline or another frame could complete a partial acceptance.
func (w *writer) writeLine(line []byte) error {
	if w.err != nil {
		return w.err
	}
	line = append(line, '\n')
	n, err := w.w.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.err = fmt.Errorf("codex: write app-server frame: %w", err)
		w.failed <- w.err
	}
	return w.err
}
