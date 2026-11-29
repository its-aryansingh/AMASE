package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/its-aryansingh/amase/internal/hooks"
	"github.com/its-aryansingh/amase/internal/policy"
)

func TestNewValidation(t *testing.T) {
	src := newFakeSource()
	cases := []struct {
		name string
		opts Options
	}{
		{"nil store", Options{Token: testToken, Addr: testAddr}},
		{"empty token", Options{Store: src, Addr: testAddr}},
		{"short token", Options{Store: src, Token: testToken[:31], Addr: testAddr}},
		{"token with space", Options{Store: src, Token: testToken + " ", Addr: testAddr}},
		{"token with semicolon", Options{Store: src, Token: testToken + ";", Addr: testAddr}},
		{"token with backslash", Options{Store: src, Token: testToken + `\`, Addr: testAddr}},
		{"token with quote", Options{Store: src, Token: testToken + `"`, Addr: testAddr}},
		{"token with plus", Options{Store: src, Token: testToken + "+", Addr: testAddr}},
		{"token with slash", Options{Store: src, Token: testToken + "/", Addr: testAddr}},
		{"token with padding", Options{Store: src, Token: testToken + "=", Addr: testAddr}},
		{"token with non-ASCII letter", Options{Store: src, Token: testToken + "é", Addr: testAddr}},
		{"empty addr", Options{Store: src, Token: testToken}},
		{"addr missing port", Options{Store: src, Token: testToken, Addr: "127.0.0.1"}},
		{"addr port zero", Options{Store: src, Token: testToken, Addr: "127.0.0.1:0"}},
		{"addr bad port", Options{Store: src, Token: testToken, Addr: "127.0.0.1:abc"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.opts); err == nil {
				t.Fatalf("New(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestSecurityHardeningTable(t *testing.T) {
	h := newTestHandler(t, Options{
		Commands: &fakeCommands{},
		Repos:    map[string]string{"0123456789ab": "/tmp/demo"},
		UI:       sampleUIFS(),
	})

	validBody := []byte(`{"repo":"0123456789ab","harness":"claude","prompt":"fix test"}`)

	cases := []struct {
		name string
		make func() *http.Request
		want int
	}{
		{
			name: "cross-origin POST 403",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validBody)
				r.Header.Set("Origin", "https://evil.example")
				return r
			},
			want: http.StatusForbidden,
		},
		{
			name: "cross-origin GET 403",
			make: func() *http.Request {
				r := newAuthedGet("/api/state")
				r.Header.Set("Origin", "http://127.0.0.1:9999")
				return r
			},
			want: http.StatusForbidden,
		},
		{
			name: "allowed Origin 127.0.0.1",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validBody)
				r.Header.Set("Origin", "http://127.0.0.1:7337")
				return r
			},
			want: http.StatusCreated,
		},
		{
			name: "allowed Origin localhost case-insensitive",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validBody)
				r.Header.Set("Origin", "http://LOCALHOST:7337")
				return r
			},
			want: http.StatusCreated,
		},
		{
			name: "bad Host 403",
			make: func() *http.Request {
				r := newAuthedGet("/api/state")
				r.Host = "evil.example:7337"
				return r
			},
			want: http.StatusForbidden,
		},
		{
			name: "wrong port Host 403",
			make: func() *http.Request {
				r := newAuthedGet("/api/state")
				r.Host = "127.0.0.1:8080"
				return r
			},
			want: http.StatusForbidden,
		},
		{
			name: "localhost Host allowed",
			make: func() *http.Request {
				r := newAuthedGet("/api/state")
				r.Host = "localhost:7337"
				return r
			},
			want: http.StatusOK,
		},
		{
			name: "missing CSRF 403",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validBody)
				r.Header.Del("X-AMASE-CSRF")
				return r
			},
			want: http.StatusForbidden,
		},
		{
			name: "wrong CSRF 403",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validBody)
				r.Header.Set("X-AMASE-CSRF", "0")
				return r
			},
			want: http.StatusForbidden,
		},
		{
			name: "no token 401",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/api/state", nil)
				r.Host = testHost
				return r
			},
			want: http.StatusUnauthorized,
		},
		{
			name: "wrong bearer token 401",
			make: func() *http.Request {
				r := newAuthedGet("/api/state")
				r.Header.Set("Authorization", "Bearer wrong-token")
				return r
			},
			want: http.StatusUnauthorized,
		},
		{
			name: "wrong cookie token 401",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/api/state", nil)
				r.Host = testHost
				r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "wrong"})
				return r
			},
			want: http.StatusUnauthorized,
		},
		{
			name: "non-JSON POST 415",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validBody)
				r.Header.Set("Content-Type", "text/plain")
				return r
			},
			want: http.StatusUnsupportedMediaType,
		},
		{
			name: "missing Content-Type POST 415",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validBody)
				r.Header.Del("Content-Type")
				return r
			},
			want: http.StatusUnsupportedMediaType,
		},
		{
			name: "JSON with charset parameter allowed",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validBody)
				r.Header.Set("Content-Type", "application/json; charset=utf-8")
				return r
			},
			want: http.StatusCreated,
		},
		{
			name: "bearer auth works",
			make: func() *http.Request {
				return newAuthedGet("/api/state")
			},
			want: http.StatusOK,
		},
		{
			name: "cookie auth works",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/api/state", nil)
				r.Host = testHost
				r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: testToken})
				return r
			},
			want: http.StatusOK,
		},
		{
			name: "OPTIONS 405 without CORS",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodOptions, "http://"+testHost+"/api/tasks", nil)
				r.Host = testHost
				return r
			},
			want: http.StatusMethodNotAllowed,
		},
		{
			name: "token query invalid 401",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/?t=wrong", nil)
				r.Host = testHost
				return r
			},
			want: http.StatusUnauthorized,
		},
		{
			name: "token query empty 401",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/?t=", nil)
				r.Host = testHost
				return r
			},
			want: http.StatusUnauthorized,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doReq(t, h, tc.make())
			if w.Code != tc.want {
				t.Fatalf("status %d (%s), want %d", w.Code, w.Body.String(), tc.want)
			}
			if tc.want >= 400 {
				if ct := w.Header().Get("Content-Type"); ct != "application/json" {
					t.Errorf("error Content-Type = %q, want application/json", ct)
				}
				code, _ := decodeErrResp(t, w.Body)
				if code == "" {
					t.Errorf("expected error code in %s", w.Body.String())
				}
			}
		})
	}
}

func TestTokenExchangeSetsStrictCookieAndRedirects(t *testing.T) {
	h := newTestHandler(t, Options{})
	req := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/?t="+testToken, nil)
	req.Host = testHost
	w := doReq(t, h, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/" {
		t.Errorf("Location = %q, want /", loc)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != sessionCookieName || c.Value != testToken || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie = %+v, want amase_session HttpOnly SameSite=Strict Path=/", c)
	}
	rawHeader := w.Header().Get("Set-Cookie")
	if !strings.Contains(rawHeader, "HttpOnly") || !strings.Contains(rawHeader, "SameSite=Strict") {
		t.Errorf("Set-Cookie = %q", rawHeader)
	}

	// Cookie returned by /?t= authenticates subsequent API calls.
	apiReq := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/api/state", nil)
	apiReq.Host = testHost
	apiReq.AddCookie(c)
	apiW := doReq(t, h, apiReq)
	if apiW.Code != http.StatusOK {
		t.Fatalf("API call with exchanged cookie returned %d", apiW.Code)
	}
}

func TestClaudeHookMountAndHardening(t *testing.T) {
	t.Run("nil hooks returns 404", func(t *testing.T) {
		h := newTestHandler(t, Options{Hooks: nil})
		req := httptest.NewRequest(http.MethodPost, "http://"+testHost+"/hooks/claude/tok123", strings.NewReader(`{}`))
		req.Host = testHost
		w := doReq(t, h, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("status %d, want 404", w.Code)
		}
	})

	t.Run("delegates without cookie CSRF or JSON Content-Type", func(t *testing.T) {
		var gotToken, gotBody string
		hookHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotToken = r.PathValue("token")
			buf := new(strings.Builder)
			_, _ = ioCopy(buf, r.Body)
			gotBody = buf.String()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		})
		h := newTestHandler(t, Options{Hooks: hookHandler})

		// Valid Host, no cookie, no CSRF, non-JSON Content-Type -> reaches hook handler.
		req := httptest.NewRequest(http.MethodPost, "http://"+testHost+"/hooks/claude/hook-tok-1", strings.NewReader(`{"hook_event_name":"Stop"}`))
		req.Host = testHost
		w := doReq(t, h, req)
		if w.Code != http.StatusOK || gotToken != "hook-tok-1" || gotBody != `{"hook_event_name":"Stop"}` {
			t.Fatalf("hook call status=%d token=%q body=%q", w.Code, gotToken, gotBody)
		}

		// Bad Host on hook path still returns 403.
		badHost := httptest.NewRequest(http.MethodPost, "http://evil.test:7337/hooks/claude/hook-tok-1", strings.NewReader(`{}`))
		badHost.Host = "evil.test:7337"
		if bw := doReq(t, h, badHost); bw.Code != http.StatusForbidden {
			t.Fatalf("bad host on hook returned %d, want 403", bw.Code)
		}

		// Cross-origin hook POST returns 403.
		badOrigin := httptest.NewRequest(http.MethodPost, "http://"+testHost+"/hooks/claude/hook-tok-1", strings.NewReader(`{}`))
		badOrigin.Host = testHost
		badOrigin.Header.Set("Origin", "https://evil.test")
		if ow := doReq(t, h, badOrigin); ow.Code != http.StatusForbidden {
			t.Fatalf("cross-origin hook returned %d, want 403", ow.Code)
		}

		// Unauthenticated GET on hook route gets 401; authenticated gets 405 (never UI fallback).
		getHookUnauth := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/hooks/claude/hook-tok-1", nil)
		getHookUnauth.Host = testHost
		if gw := doReq(t, h, getHookUnauth); gw.Code != http.StatusUnauthorized {
			t.Fatalf("unauthed GET hook returned %d, want 401", gw.Code)
		}
		getHookAuthed := newAuthedGet("/hooks/claude/hook-tok-1")
		if gw := doReq(t, h, getHookAuthed); gw.Code != http.StatusMethodNotAllowed {
			t.Fatalf("authed GET hook returned %d, want 405", gw.Code)
		}
	})

	t.Run("preserves native plain-text error from hook handler", func(t *testing.T) {
		hookHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "plain hook error", http.StatusBadRequest)
		})
		h := newTestHandler(t, Options{Hooks: hookHandler})
		req := httptest.NewRequest(http.MethodPost, "http://"+testHost+"/hooks/claude/hook-tok-1", strings.NewReader(`{}`))
		req.Host = testHost
		w := doReq(t, h, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("Content-Type = %q, want text/plain", ct)
		}
		if !strings.Contains(w.Body.String(), "plain hook error") {
			t.Errorf("body = %q, want plain hook error", w.Body.String())
		}
	})

	t.Run("real hooks.Server integration", func(t *testing.T) {
		hs, err := hooks.New(hooks.Options{Engine: policy.NewEngine()})
		if err != nil {
			t.Fatal(err)
		}
		tok := hooks.NewToken()
		if err := hs.Register(tok, hooks.Binding{
			Repo:      "0123456789ab",
			Task:      "tsk_1",
			Session:   "ses_1",
			Workspace: policy.Workspace{Root: t.TempDir(), Home: t.TempDir()},
		}); err != nil {
			t.Fatal(err)
		}
		h := newTestHandler(t, Options{Hooks: hs.Handler()})

		payload := `{"session_id":"p1","hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"a.go"},"tool_use_id":"c1"}`
		req := httptest.NewRequest(http.MethodPost, "http://"+testHost+"/hooks/claude/"+tok, strings.NewReader(payload))
		req.Host = testHost
		w := doReq(t, h, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"permissionDecision":"allow"`) {
			t.Fatalf("real hook allow status=%d body=%s", w.Code, w.Body.String())
		}

		unknownReq := httptest.NewRequest(http.MethodPost, "http://"+testHost+"/hooks/claude/unknown-token-012345", strings.NewReader(payload))
		unknownReq.Host = testHost
		if uw := doReq(t, h, unknownReq); uw.Code != http.StatusNotFound {
			t.Fatalf("unknown hook token status=%d, want 404", uw.Code)
		}
	})
}

func ioCopy(dst *strings.Builder, src interface{ Read([]byte) (int, error) }) (int, error) {
	buf := make([]byte, 512)
	total := 0
	for {
		n, err := src.Read(buf)
		if n > 0 {
			dst.Write(buf[:n])
			total += n
		}
		if err != nil {
			return total, nil
		}
	}
}
