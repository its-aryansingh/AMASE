package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/its-aryansingh/amase/internal/api"
	"github.com/its-aryansingh/amase/internal/event"
)

const issueBodyLimit = 64 << 10

type cliLookup func(file string) (string, error)
type cliRunner func(ctx context.Context, path string, args ...string) (stdout, stderr []byte, err error)

func newIssueResolver(look cliLookup, run cliRunner) func(context.Context, string) (api.Issue, error) {
	return func(ctx context.Context, url string) (api.Issue, error) {
		if _, _, ok := api.GitHubIssueLocation(url); !ok {
			return api.Issue{}, api.Error{Status: http.StatusBadRequest, Code: "invalid_request", Message: "invalid GitHub issue URL"}
		}
		path, err := look("gh")
		if err != nil {
			return api.Issue{}, api.Error{Status: http.StatusServiceUnavailable, Code: "gh_unavailable", Message: "GitHub CLI was not found on PATH"}
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		stdout, stderr, err := run(ctx, path, "issue", "view", url, "--json", "number,title,body,url")
		if err != nil {
			message := firstCLILine(stderr, 200)
			if message == "" {
				message = "GitHub CLI could not read the issue."
				if ctx.Err() == context.DeadlineExceeded {
					message = "GitHub CLI issue lookup timed out."
				}
			}
			return unavailableIssue(message)
		}
		var result struct {
			Number int
			Title  string
			Body   string
			URL    string
		}
		if err := json.Unmarshal(stdout, &result); err != nil {
			return unavailableIssue("GitHub CLI returned an unexpected issue response.")
		}
		// gh resolves a pull-request number given an issues URL; say so instead
		// of reporting the redirect as missing metadata.
		if strings.Contains(result.URL, "/pull/") {
			return unavailableIssue("That number is a pull request, not an issue. Paste an issue link.")
		}
		repo, number, ok := api.GitHubIssueLocation(result.URL)
		if !ok || result.Number != number || strings.TrimSpace(result.Title) == "" {
			return unavailableIssue("GitHub CLI returned incomplete issue metadata.")
		}
		return api.Issue{
			IssueRef: event.IssueRef{URL: result.URL, Repo: repo, Number: number, Title: result.Title},
			Body:     clipCLIText(result.Body, issueBodyLimit),
		}, nil
	}
}

func unavailableIssue(message string) (api.Issue, error) {
	return api.Issue{}, api.Error{Status: http.StatusBadGateway, Code: "issue_unavailable", Message: message}
}

// Limit child output independently of response truncation. GitHub CLI can
// escape each byte of an issue body in JSON.
func runCLI(ctx context.Context, path string, args ...string) ([]byte, []byte, error) {
	stdout, stderr := boundedCLIOutput{limit: 2 << 20}, boundedCLIOutput{limit: 4096}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(cmd.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	cmd.WaitDelay = 500 * time.Millisecond
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

type boundedCLIOutput struct {
	bytes.Buffer
	limit int
}

func (b *boundedCLIOutput) Write(p []byte) (int, error) {
	if remaining := b.limit - b.Len(); remaining > 0 {
		_, _ = b.Buffer.Write(p[:min(len(p), remaining)])
	}
	return len(p), nil
}

func firstCLILine(data []byte, limit int) string {
	line, _, _ := strings.Cut(string(data), "\n")
	return clipCLIText(strings.TrimSpace(strings.ToValidUTF8(line, "�")), limit)
}

func clipCLIText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}
