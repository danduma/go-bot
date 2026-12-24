package appmarket

import (
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
)

func (s *Service) serveAsset(w http.ResponseWriter, r *http.Request) {
	entries, err := s.Remote.Entries()
	if err != nil {
		jsonReply(w, 503, map[string]string{"error": "app_catalog_unavailable"})
		return
	}
	addresses := make([]string, 0, len(entries))
	for _, entry := range entries {
		addresses = append(addresses, entry.AssetsURL)
	}
	s.assets.Retain(addresses)
	for _, e := range entries {
		name := r.PathValue("name")
		if e.ID != r.PathValue("id") || !slices.Contains(e.Screenshots, name) {
			continue
		}
		if e.AssetsURL != "" {
			w.Header().Set("Cache-Control", "no-cache")
			if err := s.assets.Serve(w, r, s.Remote.Client, e.AssetsURL, e.ID+"/"+name); err != nil {
				jsonReply(w, 502, map[string]string{"error": "app_asset_unavailable"})
			}
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, e.AssetBase+url.PathEscape(name), nil)
		if err != nil {
			break
		}
		for _, h := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
			if v := r.Header.Get(h); v != "" {
				req.Header.Set(h, v)
			}
		}
		res, err := s.Remote.Client.Do(req)
		if err != nil {
			jsonReply(w, 502, map[string]string{"error": "app_asset_unavailable"})
			return
		}
		defer res.Body.Close()
		if res.StatusCode != 200 && res.StatusCode != 206 && res.StatusCode != 304 && res.StatusCode != 416 {
			break
		}
		for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
			if v := res.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		if t := mime.TypeByExtension(path.Ext(name)); t != "" {
			w.Header().Set("Content-Type", t)
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(res.StatusCode)
		if r.Method == http.MethodGet {
			_, _ = io.Copy(w, io.LimitReader(res.Body, 20<<20))
		}
		return
	}
	http.NotFound(w, r)
}
