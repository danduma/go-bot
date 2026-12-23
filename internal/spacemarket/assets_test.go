package spacemarket

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"kami/internal/assets"
)

func TestLatestScreenshotsUseOneTemporaryBundleWithoutApplicationDownload(t *testing.T) {
	store, account := stores(t, t.TempDir())
	archive := zipBytes(t, map[string]string{"one/cover.png": "one", "two/cover.png": "two", "one/private.png": "not declared"})
	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/assets.zip" {
			t.Error("image requested an application or per-file upstream", r.URL)
			http.NotFound(w, r)
			return
		}
		downloads.Add(1)
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	s := New(t.Context(), store, account, server.URL)
	defer s.Close()
	s.assets = &assets.Cache{Root: t.TempDir()}
	for _, id := range []string{"one", "two"} {
		s.Remote.entries = append(s.Remote.entries, Entry{ID: id, Name: Text{"en": id}, Summary: Text{"en": id},
			PackageID: id, PackageURL: server.URL + "/" + id + ".zip", SourceURL: server.URL + "/source", Size: 1,
			AssetsURL: server.URL + "/assets.zip", Screenshots: []string{"cover.png"}})
	}
	data, _ := json.Marshal(s.Remote.entries)
	if _, err := parse(data); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two"} {
		for _, method := range []string{"GET", "HEAD"} {
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, httptest.NewRequest(method, Path+"/"+id+"/assets/cover.png", nil))
			if w.Code != 200 || method == "GET" && w.Body.String() != id || method == "HEAD" && w.Body.Len() != 0 {
				t.Fatal(w.Code, w.Body)
			}
		}
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", Path+"/one/assets/private.png", nil))
	if w.Code != 404 || downloads.Load() != 1 {
		t.Fatal("undeclared resource exposed or duplicate downloads", w.Code, downloads.Load())
	}
}
