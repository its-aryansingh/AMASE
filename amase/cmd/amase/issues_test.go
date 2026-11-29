package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestIssueResolverUsesLiteralArgumentsAndCapsBody(t *testing.T) {
	const url = "https://github.com/owner/repo/issues/42"
	payload, err := json.Marshal(map[string]any{
		"url": url, "number": 42, "title": "Fix Sum", "body": strings.Repeat("界", issueBodyLimit/3+2),
	})
	if err != nil {
		t.Fatal(err)
	}
	look := func(file string) (string, error) {
		if file != "gh" {
			t.Fatalf("looked up %q", file)
		}
		return "test gh.exe", nil
	}
	run := func(ctx context.Context, path string, args ...string) ([]byte, []byte, error) {
		deadline, ok := ctx.Deadline()
		want := []string{"issue", "view", url, "--json", "number,title,body,url"}
		if path != "test gh.exe" || !reflect.DeepEqual(args, want) || !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 15*time.Second {
			t.Fatalf("runner received %q %q deadline %s", path, args, deadline)
		}
		return payload, nil, nil
	}
	resolve := newIssueResolver(look, run)
	issue, err := resolve(t.Context(), url)
	if err != nil || issue.URL != url || issue.Number != 42 || issue.Title != "Fix Sum" || issue.Repo != "owner/repo" ||
		len(issue.Body) != issueBodyLimit-1 || !utf8.ValidString(issue.Body) {
		t.Fatalf("issue=%+v error=%v size=%d", issue.IssueRef, err, len(issue.Body))
	}
	_, err = resolve(t.Context(), url+";extra")
	assertCommandError(t, err, http.StatusBadRequest, "invalid_request")
}

func TestIssueResolverReturnsSafeErrors(t *testing.T) {
	const url = "https://github.com/owner/repo/issues/42"
	firstLine := strings.Repeat("é", 150)
	for _, tc := range []struct {
		name, stdout, stderr, code, message string
		status                              int
		missing, fail                       bool
	}{
		{name: "missing", missing: true, status: 503, code: "gh_unavailable", message: "GitHub CLI was not found on PATH"},
		{name: "stderr", fail: true, stderr: firstLine + "\r\nignored", status: 502, code: "issue_unavailable", message: firstLine[:200]},
		{name: "empty stderr", fail: true, status: 502, code: "issue_unavailable", message: "GitHub CLI could not read the issue."},
		{name: "bad output", stdout: "not json", status: 502, code: "issue_unavailable", message: "GitHub CLI returned an unexpected issue response."},
		{name: "pull request", stdout: `{"url":"https://github.com/owner/repo/pull/42","number":42,"title":"Fix Sum"}`, status: 502, code: "issue_unavailable", message: "That number is a pull request, not an issue. Paste an issue link."},
		{name: "mismatched number", stdout: `{"url":"` + url + `","number":43,"title":"Fix Sum"}`, status: 502, code: "issue_unavailable", message: "GitHub CLI returned incomplete issue metadata."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolve := newIssueResolver(func(string) (string, error) {
				if tc.missing {
					return "", errors.New("missing")
				}
				return "test-gh", nil
			}, func(context.Context, string, ...string) ([]byte, []byte, error) {
				if tc.missing {
					t.Fatal("ran missing gh")
				}
				var err error
				if tc.fail {
					err = errors.New("failed")
				}
				return []byte(tc.stdout), []byte(tc.stderr), err
			})
			_, err := resolve(t.Context(), url)
			if got := assertCommandError(t, err, tc.status, tc.code); got.Message != tc.message {
				t.Fatalf("message %q", got.Message)
			}
		})
	}
}
