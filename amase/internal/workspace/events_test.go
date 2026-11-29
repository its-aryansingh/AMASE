package workspace_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/runtime"
	"github.com/its-aryansingh/amase/internal/workspace"
)

func TestToolEventOwnership(t *testing.T) {
	for _, harness := range []runtime.Harness{runtime.Claude, runtime.Codex, runtime.ACP} {
		t.Run(string(harness), func(t *testing.T) {
			var h *hooks.Server
			var hookURL string
			output := "[output truncated]\n" + strings.Repeat("é", 3000)
			largeInput, _ := json.Marshal(map[string]string{"value": strings.Repeat("x", event.MaxDataBytes)})
			adapter := scriptAdapter{harness: harness, start: func(_ context.Context, spec runtime.SessionSpec, _ runtime.Gate) (runtime.Session, error) {
				hookURL = spec.HookURL
				s := newSession(spec)
				s.send = func(s *scriptSession, _ string) (int, error) {
					if harness == runtime.Claude {
						if got := postHook(h, hookURL, `{"hook_event_name":"PreToolUse","tool_name":"Read","tool_use_id":"from-hook"}`); got != http.StatusOK {
							return 0, fmt.Errorf("registered PreToolUse hook returned %d", got)
						}
						if got := postHook(h, hookURL, `{"hook_event_name":"PostToolUse","tool_name":"Read","tool_use_id":"from-hook","tool_response":"read data"}`); got != http.StatusOK {
							return 0, fmt.Errorf("registered PostToolUse hook returned %d", got)
						}
					}
					s.emit(runtime.Event{Kind: runtime.Text, Text: strings.Repeat("a", 30<<10)})
					s.emit(runtime.Event{Kind: runtime.ToolCall, CallID: "from-adapter", Tool: "execute", Input: largeInput})
					exit := 3
					s.emit(runtime.Event{Kind: runtime.ToolResult, CallID: "from-adapter", Tool: "execute", IsError: true, ExitCode: &exit, Text: output})
					s.emit(runtime.Event{Kind: runtime.UsageEvent, Usage: &runtime.Usage{MessageID: "msg1", Model: "model", Input: 10, Output: 3, CacheRead: 4, CacheWrite: 2}})
					s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusOK})
					return s.turn, nil
				}
				return s, nil
			}}
			r := newRig(t, map[runtime.Harness]runtime.Adapter{harness: adapter}, nil)
			h = r.hooks
			r.register(t)
			info := r.create(t, harness, "test tools")
			if result := r.waitTurn(t, info.ID, 1); result.Status != runtime.StatusOK {
				t.Fatalf("turn = %+v", result)
			}
			if err := r.manager.CloseTask(r.ctx, info.ID, false); err != nil {
				t.Fatal(err)
			}
			var calls, results, attritions, messages, usage int
			for _, ev := range r.recorder.taskEvents(info.ID) {
				switch ev.Type {
				case event.ToolRequested:
					calls++
					var d event.ToolRequestedData
					decode(t, ev, &d)
					if ev.Turn != 1 || ev.Session != info.Session {
						t.Fatalf("tool call correlation = %+v", ev)
					}
					if harness == runtime.Claude {
						if d.CallID != "from-hook" {
							t.Fatalf("hooked tool call = %+v", d)
						}
					} else {
						var input struct {
							Bytes  int    `json:"bytes"`
							SHA256 string `json:"sha256"`
						}
						if err := json.Unmarshal(d.Input, &input); err != nil || input.Bytes != len(largeInput) ||
							input.SHA256 != fmt.Sprintf("%x", sha256.Sum256(largeInput)) || d.CallID != "from-adapter" {
							t.Fatalf("clamped input = %+v (%v), call = %s", input, err, d.CallID)
						}
					}
				case event.ToolCompleted:
					results++
					var d event.ToolCompletedData
					decode(t, ev, &d)
					if harness == runtime.Claude {
						if d.CallID != "from-hook" || d.OutputPrefix != "read data" {
							t.Fatalf("hooked tool result = %+v", d)
						}
					} else if d.CallID != "from-adapter" || !d.IsError || d.ExitCode == nil || *d.ExitCode != 3 ||
						d.OutputBytes != len(output) || len(d.OutputPrefix) > 4<<10 ||
						d.OutputSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(output))) {
						t.Fatalf("tool result = %+v", d)
					}
				case event.AttritionDetected:
					attritions++
					var d event.AttritionDetectedData
					decode(t, ev, &d)
					if d.CallID != "from-adapter" || d.Kind != hooks.AttritionHarnessTruncation {
						t.Fatalf("attrition = %+v", d)
					}
				case event.AssistantText:
					messages++
					var d event.AssistantTextData
					decode(t, ev, &d)
					if len(d.Text) > 16<<10 || !strings.Contains(d.Text, "bytes]") {
						t.Fatalf("assistant text was not clipped: %d bytes", len(d.Text))
					}
				case event.UsageReported:
					usage++
					var d event.UsageReportedData
					decode(t, ev, &d)
					if d.MessageID != "msg1" || d.Model != "model" || d.Input != 10 || d.Output != 3 || d.CacheRead != 4 || d.CacheWrite != 2 {
						t.Fatalf("usage = %+v", d)
					}
				}
			}
			wantAttritions := 1
			if harness == runtime.Claude {
				wantAttritions = 0
				if got := postHook(h, hookURL, `{"hook_event_name":"PreToolUse"}`); got != http.StatusNotFound {
					t.Fatalf("hook binding still exists after close: %d", got)
				}
			}
			if calls != 1 || results != 1 || attritions != wantAttritions || messages != 1 || usage != 1 {
				t.Fatalf("calls=%d results=%d attrition=%d messages=%d usage=%d", calls, results, attritions, messages, usage)
			}
		})
	}
}

func postHook(h *hooks.Server, url, body string) int {
	rec := httptest.NewRecorder()
	h.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, url, strings.NewReader(body)))
	return rec.Code
}

func TestCompactionPinsOnlyTheNextTurn(t *testing.T) {
	for _, broken := range []bool{false, true} {
		name := "valid pin"
		if broken {
			name = "load error skips pin"
		}
		t.Run(name, func(t *testing.T) {
			var got []string
			var logs bytes.Buffer
			rules := []hooks.Rule{{ID: "lint", Text: "Run the unit tests before finishing."}}
			adapter := scriptAdapter{harness: runtime.Claude, start: func(_ context.Context, spec runtime.SessionSpec, _ runtime.Gate) (runtime.Session, error) {
				s := newSession(spec)
				s.send = func(s *scriptSession, prompt string) (int, error) {
					got = append(got, prompt)
					if s.turn == 1 {
						path := filepath.Join(spec.Workdir, hooks.InvariantsRelPath)
						if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
							return 0, err
						}
						data := "[[rule]]\nid = \"lint\"\ntext = \"Run the unit tests before finishing.\"\n"
						if broken {
							data = "[unrecognized-secret-value]\n"
						}
						if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
							return 0, err
						}
						s.emit(runtime.Event{Kind: runtime.Compacted})
					}
					s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusOK})
					return s.turn, nil
				}
				return s, nil
			}}
			r := newRig(t, map[runtime.Harness]runtime.Adapter{runtime.Claude: adapter}, func(o *workspace.Options) {
				o.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			})
			r.register(t)
			info := r.create(t, runtime.Claude, "first")
			r.waitTurn(t, info.ID, 1)
			for i, prompt := range []string{"second", "third"} {
				n, err := r.manager.SendTurn(r.ctx, info.ID, prompt)
				if err != nil || n != i+2 {
					t.Fatalf("SendTurn = %d, %v", n, err)
				}
				r.waitTurn(t, info.ID, n)
			}
			pin, err := hooks.BuildPin(rules)
			if err != nil {
				t.Fatal(err)
			}
			want := "second"
			if !broken {
				want = pin.Context + "\n\n" + want
			}
			if len(got) != 3 || got[0] != "first" || got[1] != want || got[2] != "third" {
				t.Fatalf("prompts = %q", got)
			}
			if broken && (!strings.Contains(logs.String(), "could not load constraint pin") ||
				strings.Contains(logs.String(), "unrecognized-secret-value")) {
				t.Fatalf("load error diagnostic = %q", logs.String())
			}
			var second []event.Envelope
			for _, ev := range r.recorder.taskEvents(info.ID) {
				if ev.Turn == 2 {
					second = append(second, ev)
				} else if ev.Type == event.PinInjected {
					t.Fatalf("pin on turn %d", ev.Turn)
				}
			}
			tail := []event.Type{event.TurnStarted, event.CheckpointSaved, event.CheckpointSaved, event.TurnCompleted}
			if broken {
				assertTypes(t, second, tail...)
			} else {
				assertTypes(t, second, append([]event.Type{event.PinInjected}, tail...)...)
				var d event.PinInjectedData
				decode(t, second[0], &d)
				if d.BundleSHA256 != pin.BundleSHA256 || d.TokensEst != pin.TokensEst {
					t.Fatalf("pin event = %+v", d)
				}
			}
		})
	}
}

func TestWaitCancellationAndInterrupt(t *testing.T) {
	adapter := scriptAdapter{harness: runtime.ACP, start: func(_ context.Context, spec runtime.SessionSpec, _ runtime.Gate) (runtime.Session, error) {
		s := newSession(spec)
		s.send = func(s *scriptSession, _ string) (int, error) { return s.turn, nil }
		s.interrupt = func() error {
			s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusInterrupted})
			return nil
		}
		return s, nil
	}}
	r := newRig(t, map[runtime.Harness]runtime.Adapter{runtime.ACP: adapter}, nil)
	r.register(t)
	info := r.create(t, runtime.ACP, "pause here")
	ctx, cancel := context.WithCancel(r.ctx)
	cancel()
	if _, err := r.manager.WaitTurn(ctx, info.ID, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait = %v", err)
	}
	if n, err := r.manager.SendTurn(r.ctx, info.ID, "too soon"); err == nil || n != 0 {
		t.Fatalf("overlapping send = %d, %v", n, err)
	}
	if err := r.manager.Interrupt(r.ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	got := r.waitTurn(t, info.ID, 1)
	if got.Status != runtime.StatusInterrupted || got.StopReason != "interrupted" {
		t.Fatalf("Turn result = %+v", got)
	}
}

func TestClampInputUTF8AndToolResultIgnoresInput(t *testing.T) {
	// Start "é" at an odd offset so byte 4000 lands inside the 2-byte rune.
	largeUTF8, _ := json.Marshal(map[string]string{"v": "x" + strings.Repeat("é", 25000)})
	if len(largeUTF8) <= 48<<10 {
		t.Fatalf("test fixture too small to clamp: %d bytes", len(largeUTF8))
	}
	adapter := scriptAdapter{harness: runtime.Codex, start: func(_ context.Context, spec runtime.SessionSpec, _ runtime.Gate) (runtime.Session, error) {
		s := newSession(spec)
		s.send = func(s *scriptSession, _ string) (int, error) {
			s.emit(runtime.Event{Kind: runtime.ToolCall, CallID: "utf8-call", Tool: "execute", Input: largeUTF8})
			s.emit(runtime.Event{
				Kind: runtime.ToolResult, CallID: "utf8-call", Tool: "execute",
				Input: json.RawMessage(`{"truncated":true}`), Text: "ok",
			})
			s.emit(runtime.Event{Kind: runtime.TurnCompleted, Status: runtime.StatusOK})
			return s.turn, nil
		}
		return s, nil
	}}
	r := newRig(t, map[runtime.Harness]runtime.Adapter{runtime.Codex: adapter}, nil)
	r.register(t)
	info := r.create(t, runtime.Codex, "check utf8 clip and result attrition")
	if got := r.waitTurn(t, info.ID, 1); got.Status != runtime.StatusOK {
		t.Fatalf("turn = %+v", got)
	}
	if err := r.manager.CloseTask(r.ctx, info.ID, false); err != nil {
		t.Fatal(err)
	}
	var calls, results int
	for _, ev := range r.recorder.taskEvents(info.ID) {
		switch ev.Type {
		case event.ToolRequested:
			calls++
			var d event.ToolRequestedData
			decode(t, ev, &d)
			var input struct {
				Bytes  int    `json:"bytes"`
				Prefix string `json:"prefix"`
			}
			if err := json.Unmarshal(d.Input, &input); err != nil {
				t.Fatalf("unmarshal clamped input: %v", err)
			}
			if input.Bytes != len(largeUTF8) || !utf8.ValidString(input.Prefix) ||
				strings.ContainsRune(input.Prefix, utf8.RuneError) || !strings.Contains(input.Prefix, "bytes]") {
				t.Fatalf("bad clamped UTF-8 prefix: bytes=%d valid=%v prefix_tail=%q",
					input.Bytes, utf8.ValidString(input.Prefix), input.Prefix[max(0, len(input.Prefix)-32):])
			}
		case event.ToolCompleted:
			results++
		case event.AttritionDetected:
			t.Fatalf("ToolResult unexpectedly inspected Input for attrition: %+v", ev)
		}
	}
	if calls != 1 || results != 1 {
		t.Fatalf("calls=%d results=%d", calls, results)
	}
}
