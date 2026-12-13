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

func serveWeb(w http.ResponseWriter, r *http.Request, files fs.FS) bool {
	if files == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/assets/") || r.URL.Path == "/theme-init.js" {
		name := strings.TrimPrefix(r.URL.Path, "/")
		info, err := fs.Stat(files, name)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return true
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if name == "assets/licenses.txt" || name == "theme-init.js" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.FileServerFS(files).ServeHTTP(w, r)
		return true
	}
	if r.URL.Path != "/" && r.URL.Path != "/teams" && r.URL.Path != "/spaces" && r.URL.Path != "/settings/models" && r.URL.Path != "/settings/web-search" && r.URL.Path != "/settings/image-generation" && r.URL.Path != "/settings/proactive" && r.URL.Path != "/plugins" {
		id, chat := strings.CutPrefix(r.URL.Path, "/chat/")
		if spaceID, space := strings.CutPrefix(r.URL.Path, "/spaces/"); space {
			id, chat = spaceID, true
		}
		if teamID, team := strings.CutPrefix(r.URL.Path, "/teams/"); team {
			id, chat = teamID, true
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
	// srcdoc Space frames inherit this policy as well as their own scoped policy.
	// Permit their local resources and execution here; frame isolation and the
	// scoped SDK, rather than restrictions on in-memory buffers, contain apps.
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-eval' 'wasm-unsafe-eval' data: blob:; style-src 'self' 'unsafe-inline'; frame-src 'self'; img-src 'self' blob: data:; media-src 'self' blob: data:; font-src 'self' blob: data:; connect-src 'self' blob: data:; worker-src 'self' blob: data:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(data))
	return true
}
