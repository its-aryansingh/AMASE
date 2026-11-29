package api

import (
	"bytes"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

const uiCSP = "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'"

const uiNotBuiltHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>AMASE — UI not built</title>
</head>
<body>
<h1>UI not built</h1>
<p>Build the frontend assets into <code>amase/web/dist</code> with <code>npm --prefix ui run build</code> and rebuild the binary.</p>
</body>
</html>
`

var uiMimeTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".json":  "application/json",
	".woff2": "font/woff2",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".txt":   "text/plain; charset=utf-8",
}

func (s *server) serveUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", uiCSP)
	if !s.hasUIIndex() {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, uiNotBuiltHTML)
		}
		return
	}

	cleaned := path.Clean("/" + r.URL.Path)
	rel := strings.TrimPrefix(cleaned, "/")
	if rel == "" || rel == "." {
		rel = "index.html"
	}
	if fs.ValidPath(rel) {
		if info, err := fs.Stat(s.ui, rel); err == nil && !info.IsDir() {
			s.serveUIFile(w, r, rel)
			return
		}
	}
	s.serveUIFile(w, r, "index.html")
}

func (s *server) hasUIIndex() bool {
	if s.ui == nil {
		return false
	}
	info, err := fs.Stat(s.ui, "index.html")
	return err == nil && !info.IsDir()
}

func (s *server) serveUIFile(w http.ResponseWriter, r *http.Request, name string) {
	f, err := s.ui.Open(name)
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, uiNotBuiltHTML)
		}
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}

	ext := strings.ToLower(path.Ext(name))
	if ct, ok := uiMimeTypes[ext]; ok {
		w.Header().Set("Content-Type", ct)
	} else if ct := mime.TypeByExtension(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	}

	rs, ok := f.(io.ReadSeeker)
	if !ok {
		b, err := io.ReadAll(f)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		rs = bytes.NewReader(b)
	}
	// Static assets use ServeContent's native errors and range headers.
	http.ServeContent(w, r, path.Base(name), info.ModTime(), rs)
}
