package controller

import (
	"bytes"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

type WebOptions struct {
	Files fs.FS
}

// webPages are the client routes without an ID. Keep them in step with
// frontend/src/navigation/routes.ts so that refreshing a page reopens it.
var webPages = map[string]bool{
	"/": true, "/apps": true, "/tasks": true, "/memory": true, "/plugins": true,
	"/feed": true, "/ideas": true, "/goals": true, "/library": true, "/settings/personality": true,
	"/settings/models": true, "/settings/web-search": true, "/settings/image-generation": true,
	"/settings/proactive": true, "/settings/companion": true, "/settings/speech": true,
	"/settings/connections": true, "/settings/channels": true, "/settings/agents": true,
	"/settings/phone": true, "/settings/language": true,
}

// webRootFiles have stable names, so browsers must revalidate them.
var webRootFiles = map[string]bool{
	"/theme-init.js": true, "/manifest.webmanifest": true, "/icon-192.png": true, "/icon-512.png": true,
}

func serveWeb(w http.ResponseWriter, r *http.Request, files fs.FS) bool {
	if files == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/assets/") || webRootFiles[r.URL.Path] {
		name := strings.TrimPrefix(r.URL.Path, "/")
		info, err := fs.Stat(files, name)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return true
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if name == "manifest.webmanifest" {
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		if name == "assets/licenses.txt" || webRootFiles[r.URL.Path] {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.FileServerFS(files).ServeHTTP(w, r)
		return true
	}
	if !webPages[r.URL.Path] {
		id, chat := strings.CutPrefix(r.URL.Path, "/chat/")
		if appID, app := strings.CutPrefix(r.URL.Path, "/apps/"); app {
			id, chat = appID, true
		}
		if !chat || len(id) != 36 || uuid.Validate(id) != nil {
			return false
		}
	}
	data, err := fs.ReadFile(files, "index.html")
	if err != nil {
		http.Error(w, "Web UI assets unavailable", http.StatusServiceUnavailable)
		return true
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// srcdoc App frames inherit this policy as well as their own scoped policy.
	// Permit their local resources and execution here; frame isolation and the
	// scoped SDK, rather than restrictions on in-memory buffers, contain apps.
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-eval' 'wasm-unsafe-eval' data: blob:; style-src 'self' 'unsafe-inline'; frame-src 'self'; img-src 'self' blob: data:; media-src 'self' blob: data:; font-src 'self' blob: data:; connect-src 'self' blob: data:; worker-src 'self' blob: data:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(data))
	return true
}
