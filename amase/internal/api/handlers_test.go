package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

func TestNilCommandsAndVerifyReturn503(t *testing.T) {
	h := newTestHandler(t, Options{
		Repos: map[string]string{"0123456789ab": "/tmp/demo"},
	})

	cases := []struct {
		name string
		req  *http.Request
	}{
		{"create task", newAuthedJSONPost("/api/tasks", []byte(`{"repo":"0123456789ab","harness":"claude","prompt":"hi"}`))},
		{"send turn", newAuthedJSONPost("/api/tasks/tsk_1/turns", []byte(`{"prompt":"next"}`))},
		{"interrupt", newAuthedJSONPost("/api/tasks/tsk_1/interrupt", []byte(`{}`))},
		{"decide", newAuthedJSONPost("/api/approvals/apr_1", []byte(`{"decision":"allow"}`))},
		{"diff", newAuthedGet("/api/tasks/tsk_1/turns/1/diff")},
		{"rewind", newAuthedJSONPost("/api/tasks/tsk_1/rewind", []byte(`{"to_turn":1,"phase":"pre"}`))},
		{"verify", newAuthedGet("/api/audit/verify")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doReq(t, h, tc.req)
			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("status %d (%s), want 503", w.Code, w.Body.String())
			}
			code, _ := decodeErrResp(t, w.Body)
			if code != "not_ready" {
				t.Errorf("code = %q, want not_ready", code)
			}
		})
	}
}

func TestStateEndpoint(t *testing.T) {
	src := newFakeSource()
	src.state = store.State{
		LastSeq: 7,
		Daemon:  store.Daemon{StartedSeq: 1, Version: "0.1.0-mvp", PrevShutdown: event.ShutdownClean, Running: true},
		Repos:   map[string]string{"0123456789ab": "/tmp/demo"},
		Tasks: map[string]*store.Task{
			"tsk_1": {
				ID:      "tsk_1",
				RepoID:  "0123456789ab",
				Harness: "claude",
				BaseRef: "HEAD",
				Prompt:  "fix calc",
				Turns:   []*store.Turn{{N: 1, Session: "ses_1", Status: event.StatusOK, Prompt: "fix calc"}},
			},
		},
		Approvals: map[string]*store.Approval{},
		Usage:     store.Usage{Input: 10, Output: 5},
	}
	h := newTestHandler(t, Options{Store: src})
	w := doReq(t, h, newAuthedGet("/api/state"))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	var got store.State
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.LastSeq != 7 || got.Daemon.Version != "0.1.0-mvp" || got.Repos["0123456789ab"] != "/tmp/demo" || len(got.Tasks["tsk_1"].Turns) != 1 {
		t.Fatalf("state mismatch: %+v", got)
	}
}

func TestCreateTaskValidationAndRepoAllowlist(t *testing.T) {
	var seen CreateTask
	cmds := &fakeCommands{
		createFn: func(_ context.Context, r CreateTask) (string, error) {
			seen = r
			return "tsk_created", nil
		},
	}
	h := newTestHandler(t, Options{
		Commands: cmds,
		Repos:    map[string]string{"0123456789ab": `C:\work\demo`},
	})

	t.Run("by repo id", func(t *testing.T) {
		seen = CreateTask{}
		body := []byte(`{"repo":"0123456789ab","harness":"claude","model":"haiku","prompt":"fix bug","base_ref":"main","max_usd":0.5}`)
		w := doReq(t, h, newAuthedJSONPost("/api/tasks", body))
		if w.Code != http.StatusCreated {
			t.Fatalf("status %d (%s)", w.Code, w.Body.String())
		}
		if seen.RepoID != "0123456789ab" || seen.RepoPath != `C:\work\demo` || seen.Harness != "claude" || seen.MaxUSD != 0.5 {
			t.Errorf("seen = %+v", seen)
		}
		var out struct {
			TaskID string `json:"task_id"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.TaskID != "tsk_created" {
			t.Errorf("body = %s (%v)", w.Body.String(), err)
		}
	})

	t.Run("by exact registered path", func(t *testing.T) {
		seen = CreateTask{}
		body := []byte(`{"repo":"C:\\work\\demo","harness":"codex","prompt":"add readme"}`)
		w := doReq(t, h, newAuthedJSONPost("/api/tasks", body))
		if w.Code != http.StatusCreated {
			t.Fatalf("status %d (%s)", w.Code, w.Body.String())
		}
		if seen.RepoID != "0123456789ab" || seen.RepoPath != `C:\work\demo` || seen.Harness != "codex" {
			t.Errorf("seen = %+v", seen)
		}
	})

	cases := []struct {
		name     string
		body     string
		wantCode string
	}{
		{"unregistered path", `{"repo":"C:\\work\\other","harness":"claude","prompt":"hi"}`, "unknown_repo"},
		{"unregistered id", `{"repo":"deadbeef0000","harness":"claude","prompt":"hi"}`, "unknown_repo"},
		{"empty repo", `{"repo":"","harness":"claude","prompt":"hi"}`, "unknown_repo"},
		{"empty prompt", `{"repo":"0123456789ab","harness":"claude","prompt":""}`, "invalid_request"},
		{"whitespace prompt", `{"repo":"0123456789ab","harness":"claude","prompt":"   \t\n"}`, "invalid_request"},
		{"bad harness", `{"repo":"0123456789ab","harness":"goose","prompt":"hi"}`, "invalid_request"},
		{"negative max_usd", `{"repo":"0123456789ab","harness":"acp","prompt":"hi","max_usd":-1}`, "invalid_request"},
		{"unknown JSON field", `{"repo":"0123456789ab","harness":"claude","prompt":"hi","extra":true}`, "invalid_request"},
		{"trailing JSON", `{"repo":"0123456789ab","harness":"claude","prompt":"hi"}{}`, "invalid_request"},
		{"null body", `null`, "invalid_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doReq(t, h, newAuthedJSONPost("/api/tasks", []byte(tc.body)))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status %d (%s), want 400", w.Code, w.Body.String())
			}
			code, _ := decodeErrResp(t, w.Body)
			if code != tc.wantCode {
				t.Errorf("code = %q, want %q", code, tc.wantCode)
			}
		})
	}
}

func TestRequestBodyLimit413(t *testing.T) {
	h := newTestHandler(t, Options{
		Commands: &fakeCommands{},
		Repos:    map[string]string{"0123456789ab": "/tmp/demo"},
	})
	prefix := []byte(`{"repo":"0123456789ab","harness":"claude","prompt":"`)
	suffix := []byte(`"}`)

	exactPad := bytes.Repeat([]byte("a"), (1<<20)-len(prefix)-len(suffix))
	exactBody := append(append(append([]byte(nil), prefix...), exactPad...), suffix...)
	if w := doReq(t, h, newAuthedJSONPost("/api/tasks", exactBody)); w.Code != http.StatusCreated {
		t.Fatalf("exact 1 MiB body status %d (%s), want 201", w.Code, w.Body.String())
	}

	overBody := append(append(append([]byte(nil), prefix...), exactPad...), []byte(`a"}`)...)
	w := doReq(t, h, newAuthedJSONPost("/api/tasks", overBody))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d (%s), want 413", w.Code, w.Body.String())
	}
	code, _ := decodeErrResp(t, w.Body)
	if code != "body_too_large" {
		t.Errorf("code = %q, want body_too_large", code)
	}
}

func TestCommandRoutesAndErrorMapping(t *testing.T) {
	cmds := &fakeCommands{
		sendTurnFn: func(_ context.Context, taskID, prompt string) (int, error) {
			if taskID == "busy" {
				return 0, Error{Status: http.StatusConflict, Code: "turn_in_progress", Message: "turn already running"}
			}
			if taskID == "boom" {
				return 0, errors.New("secret sql error details")
			}
			return 2, nil
		},
		interruptFn: func(_ context.Context, taskID string) error {
			if taskID == "missing" {
				return &Error{Status: http.StatusNotFound, Code: "unknown_task", Message: "task not found"}
			}
			return nil
		},
		decideFn: func(_ context.Context, approvalID, decision, reason string) error {
			switch approvalID {
			case "missing":
				return Error{Status: http.StatusNotFound, Code: "unknown_approval", Message: "approval not found"}
			case "resolved":
				return Error{Status: http.StatusConflict, Code: "already_resolved", Message: "approval already resolved"}
			}
			return nil
		},
		diffFn: func(_ context.Context, taskID string, turn int) (string, error) {
			if taskID == "missing" {
				return "", Error{Status: http.StatusNotFound, Code: "diff_unavailable", Message: "no checkpoint for turn"}
			}
			return "diff --git a/a.go b/a.go\n", nil
		},
		rewindFn: func(_ context.Context, taskID string, toTurn int) (event.RewindPerformedData, error) {
			if taskID == "busy" {
				return event.RewindPerformedData{}, Error{Status: http.StatusConflict, Code: "turn_in_progress", Message: "cannot rewind while turn runs"}
			}
			return event.RewindPerformedData{
				ToRef:    "refs/amase/turns/s1/1/pre",
				UndoRef:  "refs/amase/undo/s1/1",
				Restored: []string{"calc.go"},
			}, nil
		},
	}
	h := newTestHandler(t, Options{
		Commands: cmds,
		Verify: func(_ context.Context) (AuditResult, error) {
			return AuditResult{OK: true, Records: 12, Tip: "abcd1234"}, nil
		},
	})

	// SendTurn 200 & 409 & 500 leak-free.
	w := doReq(t, h, newAuthedJSONPost("/api/tasks/tsk_1/turns", []byte(`{"prompt":"continue"}`)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"turn":2`) {
		t.Fatalf("send turn = %d %s", w.Code, w.Body.String())
	}
	w = doReq(t, h, newAuthedJSONPost("/api/tasks/busy/turns", []byte(`{"prompt":"continue"}`)))
	if w.Code != http.StatusConflict {
		t.Fatalf("busy turn = %d, want 409", w.Code)
	}
	w = doReq(t, h, newAuthedJSONPost("/api/tasks/boom/turns", []byte(`{"prompt":"continue"}`)))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("boom turn = %d, want 500", w.Code)
	}
	code, msg := decodeErrResp(t, w.Body)
	if code != "internal" || msg != "internal error" || strings.Contains(msg, "secret") {
		t.Fatalf("500 leaked internal error: code=%q msg=%q", code, msg)
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/tasks/tsk_1/turns", []byte(`{"prompt":"   "}`))); w.Code != http.StatusBadRequest {
		t.Fatalf("empty turn prompt = %d, want 400", w.Code)
	}

	// Interrupt 204 & 404 & invalid body.
	if w = doReq(t, h, newAuthedJSONPost("/api/tasks/tsk_1/interrupt", []byte(`{}`))); w.Code != http.StatusNoContent {
		t.Fatalf("interrupt = %d, want 204", w.Code)
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/tasks/missing/interrupt", []byte(`{}`))); w.Code != http.StatusNotFound {
		t.Fatalf("missing interrupt = %d, want 404", w.Code)
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/tasks/tsk_1/interrupt", []byte(`{"x":1}`))); w.Code != http.StatusBadRequest {
		t.Fatalf("interrupt unknown field = %d, want 400", w.Code)
	}

	// Decide 204, 400, 404, 409.
	if w = doReq(t, h, newAuthedJSONPost("/api/approvals/apr_1", []byte(`{"decision":"allow"}`))); w.Code != http.StatusNoContent {
		t.Fatalf("decide allow = %d, want 204", w.Code)
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/approvals/apr_1", []byte(`{"decision":"deny","reason":"unsafe"}`))); w.Code != http.StatusNoContent {
		t.Fatalf("decide deny = %d, want 204", w.Code)
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/approvals/apr_1", []byte(`{"decision":"escalate"}`))); w.Code != http.StatusBadRequest {
		t.Fatalf("decide bad = %d, want 400", w.Code)
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/approvals/missing", []byte(`{"decision":"allow"}`))); w.Code != http.StatusNotFound {
		t.Fatalf("decide missing = %d, want 404", w.Code)
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/approvals/resolved", []byte(`{"decision":"allow"}`))); w.Code != http.StatusConflict {
		t.Fatalf("decide resolved = %d, want 409", w.Code)
	}

	// Diff 200, bad turn 400, 404.
	w = doReq(t, h, newAuthedGet("/api/tasks/tsk_1/turns/1/diff"))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/x-diff; charset=utf-8" || !strings.Contains(w.Body.String(), "diff --git") {
		t.Fatalf("diff = %d ct=%q body=%q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	for _, badTurn := range []string{"0", "-1", "abc", "+1"} {
		if w = doReq(t, h, newAuthedGet("/api/tasks/tsk_1/turns/"+badTurn+"/diff")); w.Code != http.StatusBadRequest {
			t.Errorf("diff turn %q = %d, want 400", badTurn, w.Code)
		}
	}
	if w = doReq(t, h, newAuthedGet("/api/tasks/missing/turns/1/diff")); w.Code != http.StatusNotFound {
		t.Fatalf("diff missing = %d, want 404", w.Code)
	}

	// Rewind 200, bad phase/turn 400, 409.
	w = doReq(t, h, newAuthedJSONPost("/api/tasks/tsk_1/rewind", []byte(`{"to_turn":1,"phase":"pre"}`)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"undo_ref":"refs/amase/undo/s1/1"`) {
		t.Fatalf("rewind = %d %s", w.Code, w.Body.String())
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/tasks/tsk_1/rewind", []byte(`{"to_turn":1,"phase":"post"}`))); w.Code != http.StatusBadRequest {
		t.Fatalf("rewind post phase = %d, want 400", w.Code)
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/tasks/tsk_1/rewind", []byte(`{"to_turn":0,"phase":"pre"}`))); w.Code != http.StatusBadRequest {
		t.Fatalf("rewind turn 0 = %d, want 400", w.Code)
	}
	if w = doReq(t, h, newAuthedJSONPost("/api/tasks/busy/rewind", []byte(`{"to_turn":1,"phase":"pre"}`))); w.Code != http.StatusConflict {
		t.Fatalf("rewind busy = %d, want 409", w.Code)
	}

	// Verify 200.
	w = doReq(t, h, newAuthedGet("/api/audit/verify"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("verify = %d %s", w.Code, w.Body.String())
	}

	// Wrong method & unknown API path.
	if w = doReq(t, h, newAuthedGet("/api/tasks")); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/tasks = %d, want 405", w.Code)
	}
	if w = doReq(t, h, newAuthedGet("/api/nope")); w.Code != http.StatusNotFound {
		t.Fatalf("GET /api/nope = %d, want 404", w.Code)
	}
}

func TestVerifyPlainErrorDoesNotLeak(t *testing.T) {
	h := newTestHandler(t, Options{
		Verify: func(context.Context) (AuditResult, error) {
			return AuditResult{}, errors.New("C:\\secret\\path\\receipts.ndjson failed")
		},
	})
	w := doReq(t, h, newAuthedGet("/api/audit/verify"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", w.Code)
	}
	code, msg := decodeErrResp(t, w.Body)
	if code != "internal" || strings.Contains(msg, "secret") {
		t.Fatalf("leaked verify error: %q %q", code, msg)
	}
}
