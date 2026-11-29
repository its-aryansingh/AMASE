package codex

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/its-aryansingh/amase/internal/runtime"
)

type wireScope struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

type wireTurn struct {
	ID     string     `json:"id"`
	Status string     `json:"status"`
	Error  *turnError `json:"error"`
}

type turnError struct {
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codexErrorInfo"`
}

func (e *turnError) text() string {
	if e == nil {
		return ""
	}
	if !nonNull(e.Info) {
		return e.Message
	}
	var info string
	if err := json.Unmarshal(e.Info, &info); err != nil {
		info = string(e.Info)
	}
	if e.Message == "" {
		return info
	}
	return fmt.Sprintf("%s [%s]", e.Message, info)
}

type item struct {
	ID               string       `json:"id"`
	Type             string       `json:"type"`
	Status           string       `json:"status"`
	Command          string       `json:"command"`
	ExitCode         *int         `json:"exitCode"`
	AggregatedOutput string       `json:"aggregatedOutput"`
	Text             string       `json:"text"`
	Changes          []fileChange `json:"changes"`
}

type fileChange struct {
	Path string `json:"path"`
	Kind struct {
		MovePath string `json:"move_path"`
	} `json:"kind"`
}

type tokenTotal struct {
	Input      int64 `json:"inputTokens"`
	CacheRead  int64 `json:"cachedInputTokens"`
	CacheWrite int64 `json:"cacheWriteInputTokens"`
	Output     int64 `json:"outputTokens"`
}

func (c *Conn) matchesThread(id string) bool {
	thread := c.ProviderID()
	return thread != "" && (id == "" || id == thread)
}

func (c *Conn) matchesTurn(scope wireScope) bool {
	if c.active == nil || !c.matchesThread(scope.ThreadID) {
		return false
	}
	return scope.TurnID == "" || (scope.TurnID != c.lastTurnID && (c.active.id == "" || scope.TurnID == c.active.id))
}

func (c *Conn) notify(ctx context.Context, f frame) {
	switch f.Method {
	case "serverRequest/resolved":
		c.resolveApproval(f.Params)
	case "item/started", "item/completed":
		var params struct {
			wireScope
			Item json.RawMessage `json:"item"`
		}
		if json.Unmarshal(f.Params, &params) == nil && c.matchesTurn(params.wireScope) && !c.deferUntilAck(ctx, f) {
			verified := params.ThreadID == c.ProviderID() && params.TurnID == c.active.id
			c.itemEvent(ctx, params.Item, f.Method == "item/started", verified)
		}
	case "thread/tokenUsage/updated":
		var params struct {
			wireScope
			TokenUsage struct {
				Total *tokenTotal `json:"total"`
			} `json:"tokenUsage"`
		}
		if json.Unmarshal(f.Params, &params) == nil && params.TokenUsage.Total != nil &&
			c.matchesThread(params.ThreadID) && (c.active == nil || c.matchesTurn(params.wireScope)) {
			c.total = *params.TokenUsage.Total
		}
	case "error":
		var params struct {
			wireScope
			Error     *turnError `json:"error"`
			WillRetry *bool      `json:"willRetry"`
		}
		if json.Unmarshal(f.Params, &params) == nil && params.Error != nil && params.WillRetry != nil &&
			!*params.WillRetry && c.matchesThread(params.ThreadID) && (c.active == nil || c.matchesTurn(params.wireScope)) {
			ev := runtime.Event{Kind: runtime.SessionError, IsError: true, Text: params.Error.text()}
			if c.active != nil {
				ev.Turn = c.active.number
			}
			c.emit(ctx, ev)
		}
	case "turn/completed":
		var params struct {
			ThreadID string   `json:"threadId"`
			Turn     wireTurn `json:"turn"`
		}
		if json.Unmarshal(f.Params, &params) == nil && params.Turn.ID != "" &&
			c.matchesTurn(wireScope{ThreadID: params.ThreadID, TurnID: params.Turn.ID}) && !c.deferUntilAck(ctx, f) {
			c.completeTurn(ctx, params.Turn)
		}
	}
}

func (c *Conn) deferUntilAck(ctx context.Context, f frame) bool {
	turn := c.active
	if turn.id != "" {
		return false
	}
	turn.beforeAck = append(turn.beforeAck, func() {
		if c.active == turn {
			c.notify(ctx, f)
		}
	})
	return true
}

func (c *Conn) itemEvent(ctx context.Context, raw json.RawMessage, started, verified bool) {
	var it item
	if json.Unmarshal(raw, &it) != nil || it.ID == "" {
		return
	}
	ev := runtime.Event{Turn: c.active.number, CallID: it.ID, Tool: it.Type}
	if started {
		if it.Type == "commandExecution" || it.Type == "fileChange" {
			if verified {
				c.active.items[it.ID] = it
			}
			ev.Kind = runtime.ToolCall
			ev.Input = raw
			c.emit(ctx, ev)
		}
		return
	}
	switch it.Type {
	case "commandExecution":
		ev.Kind = runtime.ToolResult
		ev.ExitCode, ev.Text = it.ExitCode, it.AggregatedOutput
		ev.IsError = it.Status != "completed" || (it.ExitCode != nil && *it.ExitCode != 0)
	case "fileChange":
		ev.Kind = runtime.ToolResult
		ev.IsError = it.Status != "completed"
	case "agentMessage":
		ev = runtime.Event{Kind: runtime.Text, Turn: c.active.number, Text: it.Text}
	case "contextCompaction":
		ev = runtime.Event{Kind: runtime.Compacted, Turn: c.active.number}
	default:
		return
	}
	c.emit(ctx, ev)
}

func (c *Conn) completeTurn(ctx context.Context, done wireTurn) {
	turn := c.active
	turn.id = done.ID
	turn.cancel()
	before, total := turn.baseline, c.total
	c.emit(ctx, runtime.Event{Kind: runtime.UsageEvent, Turn: turn.number, Usage: &runtime.Usage{
		MessageID: done.ID,
		Model:     c.provider.Load().model,
		Input:     (total.Input - total.CacheRead) - (before.Input - before.CacheRead),
		Output:    total.Output - before.Output,
		CacheRead: total.CacheRead - before.CacheRead, CacheWrite: total.CacheWrite - before.CacheWrite,
	}})
	ev := runtime.Event{}
	switch done.Status {
	case "completed":
		ev.Status = runtime.StatusOK
	case "interrupted":
		ev.Status = runtime.StatusInterrupted
	default:
		ev.Status, ev.IsError, ev.Text = runtime.StatusError, true, done.Error.text()
		if ev.Text == "" {
			ev.Text = fmt.Sprintf("Codex turn ended with status %q", done.Status)
		}
	}
	c.finishTurn(ctx, ev)
}
