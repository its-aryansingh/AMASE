// Package waste audits local Claude Code transcripts without executing their
// commands or including transcript content in reports.
package waste

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"path"
	"strings"
	"time"
)

type usage struct {
	Input, Output, Read, Write int64
	CachedForHour              int64
}

func (u usage) context() int64 { return u.Input + u.Read + u.Write }
func (u usage) total() int64   { return u.context() + u.Output }
func (u usage) hourWrites() int64 {
	return min(u.Write, u.CachedForHour)
}

type response struct {
	line  int
	time  time.Time
	model string
	usage *usage
}

type toolCall struct {
	line        int
	fingerprint [32]byte
	target      string
	edit        bool
	read        bool
	bash        bool
	test        bool
	mutation    bool
	result      *toolResult
}

type toolResult struct {
	line        int
	fingerprint [32]byte
	isError     bool
	test        testOutcome
	call        *toolCall
}

type transcript struct {
	entries   int
	skipped   int
	responses []response
	calls     []*toolCall
	results   []*toolResult
}

type record struct {
	Kind       string          `json:"type"`
	Timestamp  string          `json:"timestamp"`
	Message    json.RawMessage `json:"message"`
	ToolResult json.RawMessage `json:"toolUseResult"`
}

type message struct {
	ID      string          `json:"id"`
	Model   string          `json:"model"`
	Usage   json.RawMessage `json:"usage"`
	Content json.RawMessage `json:"content"`
}

type block struct {
	Kind      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID json.RawMessage `json:"tool_use_id"`
	IsError   json.RawMessage `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

func readTranscript(ctx context.Context, r io.Reader) (transcript, error) {
	var trace transcript
	responses := make(map[string]int)
	calls := make(map[string]*toolCall)
	reader := bufio.NewReader(r)
	for line := 1; ; line++ {
		if err := ctx.Err(); err != nil {
			return transcript{}, err
		}
		raw, err := reader.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return transcript{}, fmt.Errorf("read line %d: %w", line, err)
		}
		raw = bytes.TrimSpace(raw)
		if line == 1 {
			raw = bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
		}
		if len(raw) > 0 {
			trace.addRecord(raw, line, responses, calls)
		}
		if err == io.EOF {
			return trace, nil
		}
	}
}

func (t *transcript) addRecord(raw []byte, line int, responses map[string]int, calls map[string]*toolCall) {
	var entry record
	if raw[0] != '{' || json.Unmarshal(raw, &entry) != nil {
		t.skipped++
		return
	}
	var msg message
	hasMessage := entry.Kind == "assistant" || entry.Kind == "user"
	if hasMessage && !decodeObject(entry.Message, &msg) {
		t.skipped++
		return
	}
	t.entries++
	if !hasMessage {
		return
	}
	if entry.Kind == "assistant" {
		t.addResponse(entry, msg, line, responses)
	}

	var content []json.RawMessage
	if json.Unmarshal(msg.Content, &content) != nil {
		return
	}
	blocks := make([]block, 0, len(content))
	toolResults := 0
	for _, item := range content {
		var b block
		if !decodeObject(item, &b) {
			continue
		}
		if entry.Kind == "user" && b.Kind == "tool_result" {
			// Even an unlinkable result makes row-level metadata ambiguous.
			toolResults++
		}
		blocks = append(blocks, b)
	}
	var resultMetadata json.RawMessage
	if entry.Kind == "user" && toolResults == 1 {
		resultMetadata = entry.ToolResult
	}
	for _, b := range blocks {
		switch {
		case entry.Kind == "assistant" && b.Kind == "tool_use" && b.ID != "" && b.Name != "" && calls[b.ID] == nil:
			call := newToolCall(b, line)
			calls[b.ID] = call
			t.calls = append(t.calls, call)
		case entry.Kind == "user" && b.Kind == "tool_result":
			var id string
			if json.Unmarshal(b.ToolUseID, &id) != nil {
				continue
			}
			if call := calls[id]; call != nil && call.result == nil {
				result := newToolResult(b, line, call, resultMetadata)
				call.result = result
				t.results = append(t.results, result)
			}
		}
	}
}

func (t *transcript) addResponse(entry record, msg message, line int, byID map[string]int) {
	index, exists := byID[msg.ID]
	if msg.ID == "" || !exists {
		index = len(t.responses)
		t.responses = append(t.responses, response{line: line})
		if msg.ID != "" {
			byID[msg.ID] = index
		}
	}
	call := &t.responses[index]
	if call.time.IsZero() {
		call.time, _ = time.Parse(time.RFC3339Nano, entry.Timestamp)
	}
	if msg.Model != "" {
		call.model = msg.Model
	}
	call.updateUsage(msg.Usage)
}

func (r *response) updateUsage(raw json.RawMessage) {
	var update struct {
		Input  json.RawMessage `json:"input_tokens"`
		Output json.RawMessage `json:"output_tokens"`
		Read   json.RawMessage `json:"cache_read_input_tokens"`
		Write  json.RawMessage `json:"cache_creation_input_tokens"`
		Cache  json.RawMessage `json:"cache_creation"`
	}
	if !decodeObject(raw, &update) {
		return
	}
	var counters usage
	if r.usage != nil {
		counters = *r.usage
	}
	updateCounter(&counters.Input, update.Input)
	updateCounter(&counters.Output, update.Output)
	updateCounter(&counters.Read, update.Read)
	updateCounter(&counters.Write, update.Write)
	var cache struct {
		OneHour json.RawMessage `json:"ephemeral_1h_input_tokens"`
	}
	if decodeObject(update.Cache, &cache) {
		updateCounter(&counters.CachedForHour, cache.OneHour)
	}
	if counters.Input <= math.MaxInt64-counters.Output &&
		counters.Read <= math.MaxInt64-counters.Input-counters.Output &&
		counters.Write <= math.MaxInt64-counters.Input-counters.Output-counters.Read {
		r.usage = &counters
	}
}

func updateCounter(counter *int64, raw json.RawMessage) {
	if len(raw) == 0 || raw[0] < '0' || raw[0] > '9' {
		return
	}
	var value int64
	if json.Unmarshal(raw, &value) == nil {
		*counter = value
	}
}

func newToolCall(b block, line int) *toolCall {
	var input map[string]any
	_ = decodeObject(b.Input, &input)
	call := &toolCall{line: line, fingerprint: fingerprint(b.Name, input)}
	switch b.Name {
	case "Edit", "Write", "NotebookEdit", "MultiEdit":
		call.edit, call.mutation = true, true
	case "str_replace_editor":
		operation, _ := input["command"].(string)
		switch operation {
		case "view":
			call.read = true
		case "create", "str_replace", "insert", "undo_edit":
			call.edit, call.mutation = true, true
		}
	case "Read", "NotebookRead":
		call.read = true
	case "Bash":
		call.bash = true
		command, _ := input["command"].(string)
		call.test, call.mutation = inspectShell(command)
	}
	if call.edit || call.read {
		for _, key := range []string{"file_path", "path", "notebook_path", "filePath"} {
			if value, ok := input[key].(string); ok && value != "" {
				call.target = path.Clean(strings.ReplaceAll(value, "\\", "/"))
				break
			}
		}
	}
	return call
}

func newToolResult(b block, line int, call *toolCall, metadata json.RawMessage) *toolResult {
	var toolError *bool
	if len(b.IsError) > 0 && json.Unmarshal(b.IsError, &toolError) != nil {
		toolError = nil
	}
	isError := toolError != nil && *toolError
	result := &toolResult{line: line, call: call, isError: isError}
	parts := []any{isError, decodeValue(b.Content)}
	if call.bash {
		status := bashCompletion(b.Content, metadata, toolError)
		parts = append(parts, status)
		if call.test {
			result.test = status.Outcome
		}
	}
	result.fingerprint = fingerprint("result", parts)
	return result
}

func decodeObject(raw []byte, dst any) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(dst) == nil
}

func decodeValue(raw []byte) any {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	_ = decoder.Decode(&value)
	return value
}

func fingerprint(label string, value any) [32]byte {
	// Both operands are JSON values. Marshal sorts keys in objects.
	encoded, _ := json.Marshal([]any{label, value})
	return sha256.Sum256(encoded)
}
