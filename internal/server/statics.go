package server

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

const indexMissingMessage = "Фронтенд не собран: выполните make web-build\n"

func mimeTypeFor(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".ico":
		return "image/x-icon"
	case ".webp":
		return "image/webp"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".ttf":
		return "font/ttf"
	case ".map":
		return "application/json; charset=utf-8"
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func (s *server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	static := s.cfg.Static
	if static == nil {
		http.NotFound(w, r)
		return
	}

	h := w.Header()
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}

	if ext := strings.ToLower(path.Ext(name)); ext != "" && ext != ".html" {
		if !s.serveStaticFile(w, r, static, name) {
			http.NotFound(w, r)
		}
		return
	}

	if info, err := fs.Stat(static, name); err == nil && !info.IsDir() {
		if !s.serveStaticFile(w, r, static, name) {
			http.NotFound(w, r)
		}
		return
	}

	// SPA fallback: unknown extension-less paths get index.html.
	if !s.serveStaticFile(w, r, static, "index.html") {
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte(indexMissingMessage))
		}
	}
}

func (s *server) serveStaticFile(w http.ResponseWriter, r *http.Request, static fs.FS, name string) bool {
	data, err := fs.ReadFile(static, name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.logf("статика: чтение %s: %v", name, err)
		}
		return false
	}
	h := w.Header()
	h.Set("Content-Type", mimeTypeFor(name))
	if strings.HasPrefix(name, "assets/") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	return true
}
