package controller

import (
	"net/http"
	"strings"

	spaceapi "kami/internal/spacemarket/protocol"
)

// Images cannot set account headers. Query routing is confined to market
// asset reads; catalog lookup and all upstream transfers remain Host-owned.
func isSpaceMarketAsset(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, spaceapi.Path+"/"), "/")
	return strings.HasPrefix(r.URL.Path, spaceapi.Path+"/") && len(parts) == 3 && parts[1] == "assets"
}
