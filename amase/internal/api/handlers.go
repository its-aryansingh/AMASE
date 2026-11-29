package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/its-aryansingh/amase/internal/store"
)

const maxJSONBodyBytes = 1 << 20

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"code":"internal","message":"internal error"}}`)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func writeCommandError(w http.ResponseWriter, err error) {
	var ptrErr *Error
	if errors.As(err, &ptrErr) && ptrErr != nil {
		writeExplicitError(w, *ptrErr)
		return
	}
	var valErr Error
	if errors.As(err, &valErr) {
		writeExplicitError(w, valErr)
		return
	}
	writeError(w, http.StatusInternalServerError, "internal", "internal error")
}

func writeExplicitError(w http.ResponseWriter, e Error) {
	status := e.Status
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	code := e.Code
	if code == "" {
		code = "internal"
	}
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(status)
		if msg == "" {
			msg = "internal error"
		}
	}
	writeError(w, status, code, msg)
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds 1 MiB limit")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "unable to read request body")
		return false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		writeError(w, http.StatusBadRequest, "invalid_request", "request body must be a JSON object")
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload")
		return false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_request", "trailing data in JSON payload")
		return false
	}
	return true
}

func (s *server) method(want string, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != want {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		fn(w, r)
	}
}

func (s *server) handleAPINotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "unknown endpoint")
}

func (s *server) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "not found")
}

func (s *server) handleClaudeHook(w http.ResponseWriter, r *http.Request) {
	if s.hooks == nil {
		writeError(w, http.StatusNotFound, "not_found", "hook handler not configured")
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	// Claude Code consumes the hook handler's native responses, including errors.
	s.hooks.ServeHTTP(w, r)
}

func (s *server) handleState(w http.ResponseWriter, _ *http.Request) {
	st := s.store.State()
	if st.Repos == nil {
		st.Repos = map[string]string{}
	}
	if st.Tasks == nil {
		st.Tasks = map[string]*store.Task{}
	}
	if st.Approvals == nil {
		st.Approvals = map[string]*store.Approval{}
	}
	writeJSON(w, http.StatusOK, st)
}

type createTaskRequest struct {
	Repo    string  `json:"repo"`
	Harness string  `json:"harness"`
	Agent   string  `json:"agent"`
	Model   string  `json:"model"`
	Prompt  string  `json:"prompt"`
	BaseRef string  `json:"base_ref"`
	MaxUSD  float64 `json:"max_usd"`
}

func (s *server) resolveRepo(target string) (id, dir string, ok bool) {
	if target == "" {
		return "", "", false
	}
	if path, exists := s.repos[target]; exists {
		return target, path, true
	}
	if rid, exists := s.repoByDir[target]; exists {
		return rid, target, true
	}
	return "", "", false
}

func validHarness(h string) bool {
	return h == "claude" || h == "codex" || h == "acp"
}

func (s *server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	if s.commands == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "workspace commands not ready")
		return
	}
	var req createTaskRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	repoID, repoPath, ok := s.resolveRepo(req.Repo)
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown_repo", "repository is not registered")
		return
	}
	if !validHarness(req.Harness) || strings.TrimSpace(req.Prompt) == "" || math.IsNaN(req.MaxUSD) || math.IsInf(req.MaxUSD, 0) || req.MaxUSD < 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid task specification")
		return
	}
	taskID, err := s.commands.CreateTask(r.Context(), CreateTask{
		RepoID:   repoID,
		RepoPath: repoPath,
		Harness:  req.Harness,
		Agent:    req.Agent,
		Model:    req.Model,
		Prompt:   req.Prompt,
		BaseRef:  req.BaseRef,
		MaxUSD:   req.MaxUSD,
	})
	if err != nil {
		writeCommandError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		TaskID string `json:"task_id"`
	}{TaskID: taskID})
}

type sendTurnRequest struct {
	Prompt string `json:"prompt"`
}

func (s *server) handleSendTurn(w http.ResponseWriter, r *http.Request) {
	if s.commands == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "workspace commands not ready")
		return
	}
	var req sendTurnRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "prompt is required")
		return
	}
	turn, err := s.commands.SendTurn(r.Context(), r.PathValue("id"), req.Prompt)
	if err != nil {
		writeCommandError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Turn int `json:"turn"`
	}{Turn: turn})
}

func (s *server) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	if s.commands == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "workspace commands not ready")
		return
	}
	var req struct{}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if err := s.commands.Interrupt(r.Context(), r.PathValue("id")); err != nil {
		writeCommandError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type decideRequest struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

func (s *server) handleDecide(w http.ResponseWriter, r *http.Request) {
	if s.commands == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "workspace commands not ready")
		return
	}
	var req decideRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Decision != "allow" && req.Decision != "deny" {
		writeError(w, http.StatusBadRequest, "invalid_request", "decision must be allow or deny")
		return
	}
	if err := s.commands.Decide(r.Context(), r.PathValue("id"), req.Decision, req.Reason); err != nil {
		writeCommandError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func parsePositiveTurn(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

func (s *server) handleDiff(w http.ResponseWriter, r *http.Request) {
	if s.commands == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "workspace commands not ready")
		return
	}
	turn, ok := parsePositiveTurn(r.PathValue("turn"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "turn must be a positive integer")
		return
	}
	diff, err := s.commands.Diff(r.Context(), r.PathValue("id"), turn)
	if err != nil {
		writeCommandError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/x-diff; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, diff)
}

type rewindRequest struct {
	ToTurn int    `json:"to_turn"`
	Phase  string `json:"phase"`
}

func (s *server) handleRewind(w http.ResponseWriter, r *http.Request) {
	if s.commands == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "workspace commands not ready")
		return
	}
	var req rewindRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.ToTurn < 1 || req.Phase != "pre" {
		writeError(w, http.StatusBadRequest, "invalid_request", "to_turn must be >= 1 and phase must be pre")
		return
	}
	res, err := s.commands.Rewind(r.Context(), r.PathValue("id"), req.ToTurn)
	if err != nil {
		writeCommandError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleVerify(w http.ResponseWriter, r *http.Request) {
	if s.verify == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "audit verifier not configured")
		return
	}
	res, err := s.verify(r.Context())
	if err != nil {
		writeCommandError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
