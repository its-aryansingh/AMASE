package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/paths"
	"github.com/its-aryansingh/amase/internal/store"
)

const testIssueURL = "https://github.com/owner/repo/issues/42"

func TestHarnessCatalogAndIssueRoutes(t *testing.T) {
	empty := newTestHandler(t, Options{})
	w := doReq(t, empty, newAuthedGet("/api/harnesses"))
	if w.Code != 200 || w.Body.String() != `{"harnesses":[]}` {
		t.Fatalf("empty catalog: %d %s", w.Code, w.Body)
	}
	request := func(url string) *http.Request {
		body, err := json.Marshal(map[string]string{"url": url})
		if err != nil {
			t.Fatal(err)
		}
		return newAuthedJSONPost("/api/issues/resolve", body)
	}
	if w := doReq(t, empty, request(testIssueURL)); w.Code != 503 || !strings.Contains(w.Body.String(), "not_ready") {
		t.Fatalf("no resolver: %d %s", w.Code, w.Body)
	}
	for _, url := range []string{"http://github.com/owner/repo/issues/42", "https://github.com.evil/owner/repo/issues/42",
		"https://github.com/owner/repo/pull/42", testIssueURL + "\n", testIssueURL + "?x=y"} {
		if w := doReq(t, empty, request(url)); w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_request") {
			t.Errorf("invalid URL %q: %d %s", url, w.Code, w.Body)
		}
	}
	for _, tc := range []struct {
		status int
		code   string
	}{{200, ""}, {503, "gh_unavailable"}, {502, "issue_unavailable"}} {
		h := newTestHandler(t, Options{
			Harnesses: func() []Harness { return []Harness{{ID: "acp", Agent: "gemini", Label: "Gemini (ACP)"}} },
			Issues: func(_ context.Context, url string) (Issue, error) {
				if url != testIssueURL {
					t.Fatalf("resolver received %q", url)
				}
				if tc.code != "" {
					return Issue{}, Error{Status: tc.status, Code: tc.code, Message: "first line"}
				}
				return Issue{IssueRef: event.IssueRef{URL: url, Repo: "owner/repo", Number: 42, Title: "Fix Sum"}, Body: "Details"}, nil
			},
		})
		if w := doReq(t, h, newAuthedGet("/api/harnesses")); w.Code != 200 ||
			!strings.Contains(w.Body.String(), `"agent":"gemini"`) || !strings.Contains(w.Body.String(), `"available":false`) {
			t.Fatalf("catalog: %d %s", w.Code, w.Body)
		}
		w := doReq(t, h, request(testIssueURL))
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) {
			t.Fatalf("resolve: %d %s", w.Code, w.Body)
		}
		if tc.status == 200 {
			var issue Issue
			if err := json.Unmarshal(w.Body.Bytes(), &issue); err != nil || issue.Repo != "owner/repo" || issue.Number != 42 || issue.Body != "Details" {
				t.Fatalf("resolve body: %#v %v", issue, err)
			}
		}
	}
}

func TestCompareValidatesAndReturnsPerAgentOutcomes(t *testing.T) {
	calls := 0
	h := newTestHandler(t, Options{Repos: map[string]string{"demo": "/work/demo"}, Commands: &fakeCommands{
		compareFn: func(_ context.Context, req CompareTask) (CompareResult, error) {
			calls++
			if req.RepoID != "demo" || req.RepoPath != "/work/demo" || req.Prompt != "fix" || req.Issue == nil ||
				req.Issue.Number != 42 || req.MaxUSD != .3 || req.BaseRef != "main" || req.Harnesses[0].Model != "small" {
				t.Fatalf("compare request: %#v", req)
			}
			first := CompareTaskResult{Harness: "claude", TaskID: "tsk_ok"}
			failure := &CompareTaskError{Code: "harness_unavailable", Message: "agent is unavailable"}
			if calls == 2 {
				first.TaskID, first.Error = "", failure
			}
			return CompareResult{Group: "grp_test", Tasks: []CompareTaskResult{first, {Harness: "acp", Agent: "gemini", Error: failure}}}, nil
		},
	}})
	for _, body := range []string{
		`{"repo":"stale","prompt":"fix","harnesses":[{"harness":"claude"}]}`,
		`{"repo":"demo","prompt":" ","harnesses":[{"harness":"claude"}]}`,
		`{"repo":"demo","prompt":"fix","harnesses":[]}`,
		`{"repo":"demo","prompt":"fix","harnesses":[{"harness":"claude"},{"harness":"claude","agent":"foo"}]}`,
		`{"repo":"demo","prompt":"fix","harnesses":[{"harness":"a"},{"harness":"b"},{"harness":"c"},{"harness":"d"},{"harness":"e"}]}`,
		`{"repo":"demo","prompt":"fix","issue":{"url":"https://example.com","repo":"other","number":1,"title":"Unrelated"},"harnesses":[{"harness":"claude"}]}`,
		`{"repo":"demo","prompt":"fix","base_ref":"-bad","harnesses":[{"harness":"claude"}]}`,
		`{"repo":"demo","prompt":"fix","max_usd":-1,"harnesses":[{"harness":"claude"}]}`,
		`{"repo":"demo","prompt":"fix","harnesses":[{"harness":"claude","typo":true}]}`,
	} {
		if w := doReq(t, h, newAuthedJSONPost("/api/compare", []byte(body))); w.Code != 400 {
			t.Errorf("validation: %d %s for %s", w.Code, w.Body, body)
		}
	}
	if calls != 0 {
		t.Fatalf("invalid requests reached Compare: %d", calls)
	}
	for i, repo := range []string{"demo", "/work/demo"} {
		body := `{"repo":"` + repo + `","prompt":"fix","base_ref":"main","max_usd":0.3,"issue":{"url":"` + testIssueURL +
			`","repo":"owner/repo","number":42,"title":"Fix Sum"},"harnesses":[{"harness":"claude","model":"small"},{"harness":"acp","agent":"gemini"}]}`
		w := doReq(t, h, newAuthedJSONPost("/api/compare", []byte(body)))
		var got struct {
			CompareResult
			Error errorBody
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Group != "grp_test" || len(got.Tasks) != 2 {
			t.Fatalf("compare response: %d %s (%v)", w.Code, w.Body, err)
		}
		if i == 0 && (w.Code != 201 || got.Tasks[0].TaskID != "tsk_ok") ||
			i == 1 && (w.Code != 400 || got.Error.Code != "compare_failed" || got.Tasks[0].Error == nil) ||
			got.Tasks[1].Error == nil || got.Tasks[1].Error.Code != "harness_unavailable" {
			t.Fatalf("compare status/results: %d %s", w.Code, w.Body)
		}
	}
}

func TestCompareRoutesUseWorkspaceRequestGuards(t *testing.T) {
	h := newTestHandler(t, Options{})
	for _, route := range []string{"/api/harnesses", "/api/issues/resolve", "/api/compare"} {
		post := route != "/api/harnesses"
		newRequest := func() *http.Request {
			if post {
				return newAuthedJSONPost(route, []byte("{}"))
			}
			return newAuthedGet(route)
		}
		cases := []struct {
			name   string
			alter  func(*http.Request)
			status int
		}{
			{"auth", func(r *http.Request) { r.Header.Del("Authorization") }, 401},
			{"host", func(r *http.Request) { r.Host = "example.com" }, 403},
			{"origin", func(r *http.Request) { r.Header.Set("Origin", "https://example.com") }, 403},
		}
		if post {
			cases = append(cases,
				struct {
					name   string
					alter  func(*http.Request)
					status int
				}{"csrf", func(r *http.Request) { r.Header.Del("X-AMASE-CSRF") }, 403},
				struct {
					name   string
					alter  func(*http.Request)
					status int
				}{"json", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415})
		}
		for _, check := range cases {
			r := newRequest()
			check.alter(r)
			if w := doReq(t, h, r); w.Code != check.status {
				t.Errorf("%s %s: %d %s", route, check.name, w.Code, w.Body)
			}
		}
	}
}

func TestCompareFieldsReplayAlongsideOldTaskEvents(t *testing.T) {
	opts := store.Options{Layout: paths.Layout{Root: t.TempDir()}, NoFsync: true}
	journal, _, err := store.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	old := event.Envelope{Type: event.TaskCreated, Task: "old",
		Data: json.RawMessage(`{"task_id":"old","repo_id":"demo","harness":"claude","base_ref":"HEAD","prompt":"old prompt"}`)}
	ref := event.IssueRef{URL: testIssueURL, Repo: "owner/repo", Number: 42, Title: "Fix Sum"}
	modern, err := event.New(event.TaskCreated, event.TaskCreatedData{
		TaskID: "new", RepoID: "demo", Harness: "codex", BaseRef: "HEAD", Prompt: "fix", Group: "grp_test", Issue: &ref,
	})
	if err != nil || !journal.EmitCritical(old) || !journal.EmitCritical(modern.With("demo", "new", "", 0)) {
		t.Fatalf("journal setup: %v", err)
	}
	if err := journal.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	replay, _, err := store.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = replay.Close(t.Context()) }()
	snapshot := replay.State()
	if got := snapshot.Tasks["old"]; got == nil || got.Prompt != "old prompt" || got.Issue != nil || got.Group != "" {
		t.Fatalf("old task: %#v", got)
	}
	got := snapshot.Tasks["new"]
	if got == nil || got.Group != "grp_test" || got.Issue == nil || *got.Issue != ref {
		t.Fatalf("new task: %#v", got)
	}
	got.Issue.Title = "mutated snapshot"
	if replay.State().Tasks["new"].Issue.Title != ref.Title {
		t.Fatal("snapshot mutated the store's issue reference")
	}
}
