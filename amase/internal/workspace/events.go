package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/runtime"
)

func (t *task) run() {
	defer close(t.drained)
	hooked := t.info.Harness == runtime.Claude
	var lastErr string
	endReason := "closed"
	for ev := range t.session.Events() {
		switch ev.Kind {
		case runtime.Compacted:
			t.pendingPin.Store(true)
			continue
		case runtime.SessionError:
			lastErr = clip(ev.Text, 4<<10)
			endReason = "error"
			continue
		}

		turn := t.activeTurn()
		if turn == nil || ev.Turn != turn.n {
			continue
		}
		switch ev.Kind {
		case runtime.Text:
			t.emit(event.AssistantText, ev.Turn, event.AssistantTextData{Text: journalText(ev.Text)})
		case runtime.ToolCall:
			if !hooked {
				t.emit(event.ToolRequested, ev.Turn, event.ToolRequestedData{
					CallID: event.Clip(ev.CallID, 512), Tool: clip(ev.Tool, 512), Input: clampInput(ev.Input),
				})
			}
		case runtime.ToolResult:
			if !hooked {
				t.toolCompleted(ev)
			}
		case runtime.UsageEvent:
			if u := ev.Usage; u != nil {
				t.emit(event.UsageReported, ev.Turn, event.UsageReportedData{
					MessageID: clip(u.MessageID, 512), Model: clip(u.Model, 512),
					Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
				})
			}
		case runtime.TurnCompleted:
			t.finishTurn(turn, turnResult(ev, lastErr))
			lastErr = ""
			if ev.Status == runtime.StatusOK {
				endReason = "closed"
			}
		}
	}

	t.mu.Lock()
	t.ended = true
	turn := t.active
	t.mu.Unlock()
	if turn != nil {
		endReason = "error"
		if lastErr == "" {
			lastErr = "adapter event stream ended during the turn"
		}
		t.finishTurn(turn, TurnResult{Status: runtime.StatusError, StopReason: "session_closed", Error: lastErr})
	}
	t.emit(event.SessionEnded, 0, event.SessionEndedData{Reason: endReason})
	if t.token != "" {
		t.manager.opts.Hooks.Unregister(t.token)
	}
	t.manager.opts.Broker.ForgetSession(t.info.Session)
}

func (t *task) activeTurn() *turnState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.active
}

func turnResult(ev runtime.Event, lastErr string) TurnResult {
	result := TurnResult{Status: ev.Status, CostUSD: ev.CostUSD}
	if math.IsNaN(result.CostUSD) || math.IsInf(result.CostUSD, 0) || result.CostUSD < 0 {
		result.CostUSD = 0
	}
	switch ev.Status {
	case runtime.StatusOK:
	case runtime.StatusInterrupted:
		result.StopReason = "interrupted"
	default:
		result.Status, result.StopReason = runtime.StatusError, "runtime_error"
		result.Error = clip(ev.Text, 4<<10)
		if result.Error == "" {
			result.Error = lastErr
		}
		if result.Error == "" {
			result.Error = "adapter reported a failed turn"
		}
	}
	return result
}

func (t *task) toolCompleted(ev runtime.Event) {
	callID := event.Clip(ev.CallID, 512)
	sum := sha256.Sum256([]byte(ev.Text))
	t.emit(event.ToolCompleted, ev.Turn, event.ToolCompletedData{
		CallID: callID, IsError: ev.IsError, ExitCode: ev.ExitCode,
		OutputBytes: len(ev.Text), OutputSHA256: hex.EncodeToString(sum[:]), OutputPrefix: clip(ev.Text, 4<<10),
	})
	if kind, ok := hooks.DetectAttrition(hooks.ToolOutput{
		CallID: ev.CallID, Tool: ev.Tool, Shell: true, Stdout: ev.Text, Raw: ev.Input,
	}); ok {
		t.emit(event.AttritionDetected, ev.Turn, event.AttritionDetectedData{CallID: callID, Kind: kind})
	}
}

func (t *task) emit(kind event.Type, turn int, data any) {
	t.manager.emit(kind, t.info.RepoID, t.info.ID, t.info.Session, turn, data)
}

func (m *Manager) emit(kind event.Type, repo, task, session string, turn int, data any) {
	e, err := event.New(kind, data)
	if err != nil {
		m.opts.Logger.Warn("could not encode workspace event", "type", kind, "task", task)
		return
	}
	m.opts.Store.Emit(e.With(repo, task, session, turn))
}

func journalText(s string) string {
	const small = 8 << 10
	if len(s) <= small {
		return s
	}
	text := clip(s, 16<<10)
	// JSON escaping can make a short string exceed the data budget.
	if encoded, _ := json.Marshal(text); len(encoded) > 48<<10 {
		return clip(s, small)
	}
	return text
}

func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return event.Clip(s, limit-32)
}

func clampInput(raw json.RawMessage) json.RawMessage {
	const budget = 48 << 10
	if len(raw) == 0 || len(raw) <= budget/6 && json.Valid(raw) {
		return raw
	}
	if len(raw) <= budget {
		if encoded, err := json.Marshal(raw); err == nil && len(encoded) <= budget {
			return encoded
		}
	}
	sum := sha256.Sum256(raw)
	data, _ := json.Marshal(struct {
		Bytes  int    `json:"bytes"`
		SHA256 string `json:"sha256"`
		Prefix string `json:"prefix"`
	}{Bytes: len(raw), SHA256: hex.EncodeToString(sum[:]), Prefix: string(raw[:min(len(raw), 4000)])})
	return data
}
