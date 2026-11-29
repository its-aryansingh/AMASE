package api

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestUIStaticSPAAndFallback(t *testing.T) {
	t.Run("with built UI", func(t *testing.T) {
		h := newTestHandler(t, Options{UI: sampleUIFS()})

		cases := []struct {
			name     string
			path     string
			wantCode int
			wantCT   string
			wantBody string
		}{
			{"root index", "/", http.StatusOK, "text/html", "<body>ok</body>"},
			{"explicit index.html without redirect", "/index.html", http.StatusOK, "text/html", "<body>ok</body>"},
			{"js asset", "/assets/app.js", http.StatusOK, "text/javascript", `console.log("ok");`},
			{"css asset", "/styles/a.css", http.StatusOK, "text/css", "body{color:#000}"},
			{"SPA fallback route", "/tasks/tsk_123", http.StatusOK, "text/html", "<body>ok</body>"},
			{"unknown api returns JSON 404", "/api/nope", http.StatusNotFound, "application/json", `"not_found"`},
			{"unknown hooks returns JSON 404", "/hooks/other", http.StatusNotFound, "application/json", `"not_found"`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "http://"+testHost+tc.path, nil)
				req.Host = testHost
				if strings.HasPrefix(tc.path, "/api/") || strings.HasPrefix(tc.path, "/hooks/") {
					req.Header.Set("Authorization", "Bearer "+testToken)
				}
				w := doReq(t, h, req)
				if w.Code != tc.wantCode {
					t.Fatalf("status %d (%s), want %d", w.Code, w.Body.String(), tc.wantCode)
				}
				if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, tc.wantCT) {
					t.Errorf("Content-Type = %q, want %q", ct, tc.wantCT)
				}
				if !strings.Contains(w.Body.String(), tc.wantBody) {
					t.Errorf("body = %q, want %q", w.Body.String(), tc.wantBody)
				}
				if !strings.HasPrefix(tc.path, "/api/") && !strings.HasPrefix(tc.path, "/hooks/") {
					if csp := w.Header().Get("Content-Security-Policy"); csp != uiCSP {
						t.Errorf("CSP = %q, want %q", csp, uiCSP)
					}
				}
			})
		}

		t.Run("invalid byte range preserves plain 416 with Content-Range", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/assets/app.js", nil)
			req.Host = testHost
			req.Header.Set("Range", "bytes=9999-")
			w := doReq(t, h, req)
			if w.Code != http.StatusRequestedRangeNotSatisfiable {
				t.Fatalf("status %d, want 416", w.Code)
			}
			if cr := w.Header().Get("Content-Range"); cr != "bytes */18" {
				t.Errorf("Content-Range = %q, want bytes */18", cr)
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Errorf("Content-Type = %q, want text/plain", ct)
			}
		})
	})

	t.Run("missing UI or index.html serves built-in page", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			ui   fs.FS
		}{
			{"nil UI", nil},
			{"empty FS", fstest.MapFS{}},
			{"index.html is dir", fstest.MapFS{"index.html/sub.txt": {Data: []byte("x")}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := newTestHandler(t, Options{UI: tc.ui})
				req := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/", nil)
				req.Host = testHost
				w := doReq(t, h, req)
				if w.Code != http.StatusOK {
					t.Fatalf("status %d, want 200", w.Code)
				}
				if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
					t.Errorf("Content-Type = %q", ct)
				}
				if csp := w.Header().Get("Content-Security-Policy"); csp != uiCSP {
					t.Errorf("CSP = %q, want %q", csp, uiCSP)
				}
				if !strings.Contains(w.Body.String(), "UI not built") {
					t.Errorf("body = %q, want UI not built", w.Body.String())
				}

				headReq := httptest.NewRequest(http.MethodHead, "http://"+testHost+"/", nil)
				headReq.Host = testHost
				hw := doReq(t, h, headReq)
				if hw.Code != http.StatusOK || hw.Body.Len() != 0 {
					t.Errorf("HEAD / status=%d bodyLen=%d", hw.Code, hw.Body.Len())
				}
			})
		}
	})
}
