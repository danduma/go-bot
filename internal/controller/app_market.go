package controller

import (
	"net/http"
	"strings"

	appapi "kami/internal/appmarket/protocol"
)

// Images cannot set account headers. Query routing is confined to market
// asset reads; catalog lookup and all upstream transfers remain Host-owned.
func isAppMarketAsset(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, appapi.Path+"/"), "/")
	return strings.HasPrefix(r.URL.Path, appapi.Path+"/") && len(parts) == 3 && parts[1] == "assets"
}
