package controller

import (
	"net/http"
	"strings"

	"kami/extensions/catalog"
)

// Asset elements cannot send X-User-ID. This route only validates account
// routing and proxies bytes; all release lookup and upstream fetching is Host-owned.
func (m *Manager) forwardPluginAsset(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, catalog.AssetPrefix) {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(405)
		return true
	}
	id, queryID := r.Header.Get(UserHeader), r.URL.Query().Get("userId")
	if id != "" && queryID != "" && id != queryID {
		httpError(w, 400, "conflicting user identifiers")
		return true
	}
	if id == "" {
		id = queryID
	}
	if !userName.MatchString(id) {
		httpError(w, 400, "provide a valid X-User-ID")
		return true
	}
	query := r.URL.Query()
	query.Del("userId")
	r.URL.RawQuery = query.Encode()
	m.forward(w, r, id)
	return true
}
