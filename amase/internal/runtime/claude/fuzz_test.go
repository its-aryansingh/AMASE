package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzNDJSONReader(f *testing.F) {
	goldenFiles := []string{
		filepath.Join("..", "..", "..", "testdata", "golden", "claude", "duplex-allow-then-hook-deny.ndjson"),
		filepath.Join("..", "fake", "testdata", "claude", "can-use-tool-deny.ndjson"),
		filepath.Join("..", "fake", "testdata", "claude", "interrupt-running-pending-idle.ndjson"),
	}
	for _, p := range goldenFiles {
		raw, err := os.ReadFile(p)
		if err != nil {
			f.Fatalf("read seed %s: %v", p, err)
		}
		var stream bytes.Buffer
		for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
			var g struct {
				Msg json.RawMessage `json:"msg"`
			}
			if json.Unmarshal(line, &g) == nil && len(g.Msg) > 0 {
				f.Add([]byte(g.Msg))
				stream.Write(g.Msg)
				stream.WriteByte('\n')
			}
		}
		if stream.Len() > 0 {
			f.Add(stream.Bytes())
		}
	}

	big := strings.Repeat("x", 70<<10)
	seeds := [][]byte{
		[]byte(""),
		[]byte("\n\r\n   \t  \n"),
		[]byte("not json\n"),
		[]byte("[1,2,3]\n"),
		[]byte("null\n"),
		[]byte("{}\n"),
		[]byte(`{"type":"system","subtype":"init","session_id":"s1"}` + "\r\n"),
		[]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"` + big + `"}]}}` + "\n"),
		[]byte(`{"type":"amase_unknown_frame","x":1}` + "\n" + `{"type":"result","subtype":"success"}`),
		[]byte(`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool"}}`),
		[]byte(`{"type":"broken`),
		[]byte("\x00\xff{\"type\":\"x\"}\n"),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		d := NewDecoder(bytes.NewReader(data))
		for {
			fr, err := d.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			var se *SyntaxError
			if errors.As(err, &se) {
				if len(se.Line) > 256 {
					t.Fatalf("SyntaxError.Line len = %d, want <= 256", len(se.Line))
				}
				_ = se.Error()
				_ = se.Unwrap()
				continue
			}
			if err != nil {
				t.Fatalf("Next returned unexpected non-SyntaxError: %v", err)
			}
			if len(fr.Raw) == 0 || fr.Raw[0] != '{' {
				t.Fatalf("decoded frame has invalid Raw prefix: %q", fr.Raw)
			}
			if !json.Valid(fr.Raw) {
				t.Fatalf("decoded frame Raw is not valid JSON: %q", fr.Raw)
			}
		}
	})
}
