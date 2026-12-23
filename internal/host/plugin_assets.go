package host

import (
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"kami/extensions/catalog"
	"kami/internal/assets"
)

// Resources are available before installation. Clients can select only an
// asset declared by a reviewed release, never an arbitrary download URL.
func (m *hostPluginSettings) servePluginAsset(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, catalog.AssetPrefix) {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(405)
		return true
	}
	id, _, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, catalog.AssetPrefix), "/")
	if !ok {
		http.NotFound(w, r)
		return true
	}
	entries, err := m.marketEntries(r.Context())
	if err != nil {
		settingsError(w, 503, "plugin_catalog_unavailable")
		return true
	}
	entries = catalog.Latest(entries)
	m.assetsOnce.Do(func() {
		if m.assets == nil {
			m.assets = assets.New("plugins")
		}
	})
	cache := m.assets
	addresses := make([]string, 0, len(entries))
	for _, entry := range entries {
		addresses = append(addresses, entry.AssetsURL)
	}
	cache.Retain(addresses)
	for _, entry := range entries {
		if entry.ID != id {
			continue
		}
		allowed := r.URL.Path == entry.Icon
		for _, tutorial := range entry.Tutorials {
			allowed = allowed || r.URL.Path == tutorial.Video || r.URL.Path == tutorial.Poster
		}
		if !allowed {
			continue
		}
		name := strings.TrimPrefix(r.URL.Path, catalog.AssetPrefix+id+"/")
		if strings.ContainsAny(name, "/\\?#") || name == "" || name == "." || name == ".." {
			continue
		}
		if entry.AssetsURL != "" {
			client := http.DefaultClient
			if m.market != nil && m.market.Client != nil {
				client = m.market.Client
			}
			w.Header().Set("Cache-Control", "no-cache")
			if err := cache.Serve(w, r, client, entry.AssetsURL, id+"/"+name); err != nil {
				settingsError(w, 502, "plugin_asset_unavailable")
			}
			return true
		}
		request, e := http.NewRequestWithContext(r.Context(), r.Method, entry.AssetBase+url.PathEscape(name), nil)
		if e != nil {
			settingsError(w, 502, "plugin_asset_unavailable")
			return true
		}
		for _, header := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
			if v := r.Header.Get(header); v != "" {
				request.Header.Set(header, v)
			}
		}
		client := http.DefaultClient
		if m.market != nil && m.market.Client != nil {
			client = m.market.Client
		}
		assetClient := *client
		assetClient.Timeout = 2 * time.Minute
		response, e := assetClient.Do(request)
		if e != nil {
			settingsError(w, 502, "plugin_asset_unavailable")
			return true
		}
		defer response.Body.Close()
		if response.StatusCode != 200 && response.StatusCode != 206 && response.StatusCode != 304 && response.StatusCode != 416 {
			http.NotFound(w, r)
			return true
		}
		for _, header := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
			if v := response.Header.Get(header); v != "" {
				w.Header().Set(header, v)
			}
		}
		if contentType := mime.TypeByExtension(path.Ext(name)); contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(response.StatusCode)
		if r.Method == http.MethodGet {
			_, _ = io.Copy(w, io.LimitReader(response.Body, 100<<20))
		}
		return true
	}
	http.NotFound(w, r)
	return true
}
