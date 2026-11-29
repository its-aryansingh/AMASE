package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"mime"
	"net/http"
	"strings"
)

const sessionCookieName = "amase_session"

func sha256Bytes(s string) [32]byte {
	return sha256.Sum256([]byte(s))
}

func (s *server) tokenMatch(candidate string) bool {
	if candidate == "" {
		return false
	}
	sum := sha256Bytes(candidate)
	return subtle.ConstantTimeCompare(sum[:], s.tokenHash[:]) == 1
}

func (s *server) harden(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		if isAPIPath(r.URL.Path) {
			h.Set("Cache-Control", "no-store")
		}

		if !s.allowedHost(r.Host) {
			writeError(w, http.StatusForbidden, "forbidden", "host not allowed")
			return
		}
		if !s.allowedOrigin(r.Header.Values("Origin")) {
			writeError(w, http.StatusForbidden, "forbidden", "origin not allowed")
			return
		}
		if r.Method == http.MethodOptions {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "options not supported")
			return
		}

		// Claude Code posts hook payloads without session cookies, CSRF headers, or
		// guaranteed JSON headers; hooks authenticate via their own path token.
		if isClaudeHookPost(r) {
			next.ServeHTTP(w, r)
			return
		}

		if !s.authExempt(r) && !s.authorized(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}

		if r.Method == http.MethodPost {
			if !isJSONContentType(r.Header.Get("Content-Type")) {
				writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
				return
			}
			csrf := r.Header.Values("X-AMASE-CSRF")
			if len(csrf) != 1 || csrf[0] != "1" {
				writeError(w, http.StatusForbidden, "forbidden", "missing or invalid X-AMASE-CSRF header")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (s *server) allowedHost(host string) bool {
	return host == "127.0.0.1:"+s.port || strings.EqualFold(host, "localhost:"+s.port)
}

func (s *server) allowedOrigin(origins []string) bool {
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	o := origins[0]
	return o == "http://127.0.0.1:"+s.port || strings.EqualFold(o, "http://localhost:"+s.port)
}

func (s *server) authExempt(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if isAPIPath(r.URL.Path) || isHooksPath(r.URL.Path) {
		return false
	}
	// GET /?t=<token> validates its query token directly in handleRoot.
	return true
}

func (s *server) authorized(r *http.Request) bool {
	if c, err := r.Cookie(sessionCookieName); err == nil && s.tokenMatch(c.Value) {
		return true
	}
	auth := r.Header.Get("Authorization")
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		if s.tokenMatch(auth[7:]) {
			return true
		}
	}
	return false
}

func isAPIPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/")
}

func isHooksPath(p string) bool {
	return p == "/hooks" || strings.HasPrefix(p, "/hooks/")
}

func isClaudeHookPost(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/hooks/claude/")
	return ok && rest != "" && !strings.Contains(rest, "/")
}

func isJSONContentType(ct string) bool {
	if ct == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	return err == nil && mediaType == "application/json"
}

func (s *server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/" && r.URL.Query().Has("t") {
		if !s.tokenMatch(r.URL.Query().Get("t")) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid token")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    s.token,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	s.serveUI(w, r)
}
