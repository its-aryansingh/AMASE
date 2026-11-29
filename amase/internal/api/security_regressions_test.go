package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSecurityRegressions(t *testing.T) {
	h := newTestHandler(t, Options{
		Commands: &fakeCommands{},
		Repos:    map[string]string{"0123456789ab": "/tmp/demo"},
		UI:       sampleUIFS(),
	})

	validTask := []byte(`{"repo":"0123456789ab","harness":"claude","prompt":"fix test"}`)
	validTurn := []byte(`{"prompt":"next"}`)
	validDecide := []byte(`{"decision":"allow"}`)
	validRewind := []byte(`{"to_turn":1,"phase":"pre"}`)
	oversized := append(append([]byte(`{"prompt":"`), bytes.Repeat([]byte("x"), maxJSONBodyBytes)...), []byte(`"}`)...)

	cases := []struct {
		name      string
		make      func() *http.Request
		want      int
		wantCode  string
		noCookies bool
	}{
		{
			name: "cross-origin POST 403",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validTask)
				r.Header.Set("Origin", "https://evil.example")
				return r
			},
			want:     http.StatusForbidden,
			wantCode: "forbidden",
		},
		{
			name: "cross-origin wrong local port POST 403",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validTask)
				r.Header.Set("Origin", "http://127.0.0.1:9999")
				return r
			},
			want:     http.StatusForbidden,
			wantCode: "forbidden",
		},
		{
			name: "duplicated Origin POST 403",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validTask)
				r.Header.Add("Origin", "http://127.0.0.1:7337")
				r.Header.Add("Origin", "https://evil.example")
				return r
			},
			want:     http.StatusForbidden,
			wantCode: "forbidden",
		},
		{
			name: "bad Host 403",
			make: func() *http.Request {
				r := newAuthedGet("/api/state")
				r.Host = "evil.example:7337"
				return r
			},
			want:     http.StatusForbidden,
			wantCode: "forbidden",
		},
		{
			name: "empty Host 403",
			make: func() *http.Request {
				r := newAuthedGet("/api/state")
				r.Host = ""
				return r
			},
			want:     http.StatusForbidden,
			wantCode: "forbidden",
		},
		{
			name: "host missing port 403",
			make: func() *http.Request {
				r := newAuthedGet("/api/state")
				r.Host = "127.0.0.1"
				return r
			},
			want:     http.StatusForbidden,
			wantCode: "forbidden",
		},
		{
			name: "missing X-AMASE-CSRF 403",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validTask)
				r.Header.Del("X-AMASE-CSRF")
				return r
			},
			want:     http.StatusForbidden,
			wantCode: "forbidden",
		},
		{
			name: "duplicated X-AMASE-CSRF 403",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validTask)
				r.Header.Add("X-AMASE-CSRF", "1")
				return r
			},
			want:     http.StatusForbidden,
			wantCode: "forbidden",
		},
		{
			name: "duplicated mixed X-AMASE-CSRF 403",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/approvals/apr_1", validDecide)
				r.Header.Add("X-AMASE-CSRF", "0")
				return r
			},
			want:     http.StatusForbidden,
			wantCode: "forbidden",
		},
		{
			name: "no token GET 401",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/api/state", nil)
				r.Host = testHost
				return r
			},
			want:     http.StatusUnauthorized,
			wantCode: "unauthorized",
		},
		{
			name: "no token POST 401",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, "http://"+testHost+"/api/tasks", bytes.NewReader(validTask))
				r.Host = testHost
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("X-AMASE-CSRF", "1")
				return r
			},
			want:     http.StatusUnauthorized,
			wantCode: "unauthorized",
		},
		{
			name: "wrong bearer token 401",
			make: func() *http.Request {
				r := newAuthedGet("/api/state")
				r.Header.Set("Authorization", "Bearer wrong-token")
				return r
			},
			want:     http.StatusUnauthorized,
			wantCode: "unauthorized",
		},
		{
			name: "wrong cookie token 401",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/api/events", nil)
				r.Host = testHost
				r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "wrong-cookie"})
				return r
			},
			want:     http.StatusUnauthorized,
			wantCode: "unauthorized",
		},
		{
			name: "non-JSON POST text/plain 415",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks", validTask)
				r.Header.Set("Content-Type", "text/plain")
				return r
			},
			want:     http.StatusUnsupportedMediaType,
			wantCode: "unsupported_media_type",
		},
		{
			name: "non-JSON POST form-urlencoded 415",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/approvals/apr_1", validDecide)
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return r
			},
			want:     http.StatusUnsupportedMediaType,
			wantCode: "unsupported_media_type",
		},
		{
			name: "malformed Content-Type POST 415",
			make: func() *http.Request {
				r := newAuthedJSONPost("/api/tasks/tsk_1/turns", validTurn)
				r.Header.Set("Content-Type", "application/json;;;")
				return r
			},
			want:     http.StatusUnsupportedMediaType,
			wantCode: "unsupported_media_type",
		},
		{
			name: "oversized body /api/tasks 413",
			make: func() *http.Request {
				return newAuthedJSONPost("/api/tasks", oversized)
			},
			want:     http.StatusRequestEntityTooLarge,
			wantCode: "body_too_large",
		},
		{
			name: "oversized body /api/tasks/{id}/turns 413",
			make: func() *http.Request {
				return newAuthedJSONPost("/api/tasks/tsk_1/turns", oversized)
			},
			want:     http.StatusRequestEntityTooLarge,
			wantCode: "body_too_large",
		},
		{
			name: "oversized body /api/approvals/{id} 413",
			make: func() *http.Request {
				return newAuthedJSONPost("/api/approvals/apr_1", oversized)
			},
			want:     http.StatusRequestEntityTooLarge,
			wantCode: "body_too_large",
		},
		{
			name: "oversized body /api/tasks/{id}/rewind 413",
			make: func() *http.Request {
				return newAuthedJSONPost("/api/tasks/tsk_1/rewind", oversized)
			},
			want:     http.StatusRequestEntityTooLarge,
			wantCode: "body_too_large",
		},
		{
			name: "oversized body /api/tasks/{id}/interrupt 413",
			make: func() *http.Request {
				return newAuthedJSONPost("/api/tasks/tsk_1/interrupt", oversized)
			},
			want:     http.StatusRequestEntityTooLarge,
			wantCode: "body_too_large",
		},
		{
			name: "valid rewind succeeds",
			make: func() *http.Request {
				return newAuthedJSONPost("/api/tasks/tsk_1/rewind", validRewind)
			},
			want: http.StatusOK,
		},
		{
			name: "GET /?t=bad 401 and sets no cookie",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/?t=bad", nil)
				r.Host = testHost
				return r
			},
			want:      http.StatusUnauthorized,
			wantCode:  "unauthorized",
			noCookies: true,
		},
		{
			name: "GET /?t=empty 401 and sets no cookie",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/?t=", nil)
				r.Host = testHost
				return r
			},
			want:      http.StatusUnauthorized,
			wantCode:  "unauthorized",
			noCookies: true,
		},
		{
			name: "GET /?t=valid bad Host 403 and sets no cookie",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://evil.example:7337/?t="+testToken, nil)
				r.Host = "evil.example:7337"
				return r
			},
			want:      http.StatusForbidden,
			wantCode:  "forbidden",
			noCookies: true,
		},
		{
			name: "GET /?t=valid cross-origin 403 and sets no cookie",
			make: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/?t="+testToken, nil)
				r.Host = testHost
				r.Header.Set("Origin", "https://evil.example")
				return r
			},
			want:      http.StatusForbidden,
			wantCode:  "forbidden",
			noCookies: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doReq(t, h, tc.make())
			if w.Code != tc.want {
				t.Fatalf("status = %d (%s), want %d", w.Code, w.Body.String(), tc.want)
			}
			if tc.noCookies {
				if got := w.Result().Cookies(); len(got) != 0 {
					t.Fatalf("unexpected cookies set: %+v", got)
				}
				if raw := w.Header().Values("Set-Cookie"); len(raw) != 0 {
					t.Fatalf("unexpected Set-Cookie header: %v", raw)
				}
			}
			if tc.want >= 400 {
				if ct := w.Header().Get("Content-Type"); ct != "application/json" {
					t.Errorf("error Content-Type = %q, want application/json", ct)
				}
				code, _ := decodeErrResp(t, w.Body)
				if code != tc.wantCode {
					t.Errorf("error code = %q, want %q", code, tc.wantCode)
				}
			}
		})
	}
}
