package api

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/its-aryansingh/amase/internal/event"
)

var githubIssueURL = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/issues/([0-9]+)$`)

// Issue is the GitHub metadata and body returned to the task editor.
type Issue struct {
	event.IssueRef
	Body string `json:"body"`
}

// GitHubIssueLocation extracts a repository and number from a GitHub issue URL.
func GitHubIssueLocation(url string) (repo string, number int, ok bool) {
	if parts := githubIssueURL.FindStringSubmatch(url); parts != nil {
		n, err := strconv.Atoi(parts[2])
		if err == nil && n > 0 {
			return parts[1], n, true
		}
	}
	return "", 0, false
}

func validIssueRef(issue *event.IssueRef) bool {
	if issue == nil {
		return true
	}
	repo, number, ok := GitHubIssueLocation(issue.URL)
	return ok && strings.EqualFold(repo, issue.Repo) && number == issue.Number &&
		strings.TrimSpace(issue.Title) != "" && len(issue.Title) <= 4096 && len(issue.URL) <= 2048
}

func (s *server) handleResolveIssue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if !githubIssueURL.MatchString(req.URL) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid GitHub issue URL")
		return
	}
	if s.issues == nil {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "issue resolution is not configured")
		return
	}
	issue, err := s.issues(r.Context(), req.URL)
	if err != nil {
		writeCommandError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, issue)
}
