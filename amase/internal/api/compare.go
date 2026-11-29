package api

import (
	"math"
	"net/http"
	"strings"

	"github.com/its-aryansingh/amase/internal/event"
)

// CompareTask carries the shared workspace parameters for a set of agents.
type CompareTask struct {
	RepoID    string
	RepoPath  string
	Prompt    string
	Issue     *event.IssueRef
	BaseRef   string
	MaxUSD    float64
	Harnesses []CompareHarness
}

type CompareHarness struct {
	Harness string `json:"harness"`
	Agent   string `json:"agent,omitempty"`
	Model   string `json:"model,omitempty"`
}

type CompareResult struct {
	Group string              `json:"group"`
	Tasks []CompareTaskResult `json:"tasks"`
}

type CompareTaskResult struct {
	Harness string            `json:"harness"`
	Agent   string            `json:"agent,omitempty"`
	TaskID  string            `json:"task_id,omitempty"`
	Error   *CompareTaskError `json:"error,omitempty"`
}

type CompareTaskError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func distinctHarnesses(harnesses []CompareHarness) bool {
	if len(harnesses) < 1 || len(harnesses) > 4 {
		return false
	}
	seen := make(map[[2]string]bool, len(harnesses))
	for _, entry := range harnesses {
		if entry.Harness == "" || strings.TrimSpace(entry.Harness) != entry.Harness ||
			strings.TrimSpace(entry.Agent) != entry.Agent || len(entry.Harness) > 128 || len(entry.Agent) > 128 {
			return false
		}
		key := [2]string{entry.Harness, ""}
		if entry.Harness == "acp" {
			key[1] = entry.Agent
		}
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func (s *server) handleCompare(w http.ResponseWriter, r *http.Request) {
	if s.commands == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "workspace commands not ready")
		return
	}
	var req struct {
		Repo      string           `json:"repo"`
		Prompt    string           `json:"prompt"`
		Issue     *event.IssueRef  `json:"issue"`
		BaseRef   string           `json:"base_ref"`
		MaxUSD    float64          `json:"max_usd"`
		Harnesses []CompareHarness `json:"harnesses"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	repoID, repoPath, ok := s.resolveRepo(req.Repo)
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown_repo", "repository is not registered")
		return
	}
	if !distinctHarnesses(req.Harnesses) || strings.TrimSpace(req.Prompt) == "" || !validIssueRef(req.Issue) ||
		math.IsNaN(req.MaxUSD) || math.IsInf(req.MaxUSD, 0) || req.MaxUSD < 0 || strings.HasPrefix(req.BaseRef, "-") {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid comparison specification")
		return
	}
	result, err := s.commands.Compare(r.Context(), CompareTask{
		RepoID: repoID, RepoPath: repoPath, Prompt: req.Prompt, Issue: req.Issue,
		BaseRef: req.BaseRef, MaxUSD: req.MaxUSD, Harnesses: req.Harnesses,
	})
	if err != nil {
		writeCommandError(w, err)
		return
	}
	for _, task := range result.Tasks {
		if task.TaskID != "" {
			writeJSON(w, http.StatusCreated, result)
			return
		}
	}
	writeJSON(w, http.StatusBadRequest, struct {
		CompareResult
		Error errorBody `json:"error"`
	}{result, errorBody{Code: "compare_failed", Message: "No agents could be started."}})
}
