package controller

import (
	"net/http"
	"strings"

	"kami/extensions/catalog"
)

// This route only checks the session and proxies bytes; all release lookup and
// upstream fetching is Host-owned.
func (m *Manager) forwardPluginAsset(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, catalog.AssetPrefix) {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(405)
		return true
	}
	if id, ok := m.requireUser(w, r); ok {
		m.forward(w, r, id)
	}
	return true
}
