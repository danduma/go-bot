package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kami/internal/config"
)

func TestControllerOnlyRoutesPluginAssetsToTheAccountHost(t *testing.T) {
	calls := 0
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer alice-token" || r.Header.Get(UserHeader) != "" || r.URL.Query().Get("userId") != "" {
			t.Error("invalid account routing", r.Header, r.URL)
		}
		if r.URL.Path != "/assets/plugins/officecli/setup.en.mp4" || r.URL.Query().Get("v") != "0.1.0" {
			t.Error(r.URL)
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeContent(w, r, "setup.en.mp4", time.Time{}, bytes.NewReader([]byte("0123456789")))
	}))
	defer host.Close()
	store := &memoryStore{records: map[string]Account{"alice": {DesiredState: running, HostID: "a", HostEndpoint: host.URL, HostToken: "alice-token"}, "bob": {DesiredState: stopped}}}
	manager := New(config.Default(), nil, store)
	call := func(method, suffix, header string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:8080/assets/plugins/officecli/setup.en.mp4?v=0.1.0"+suffix, nil)
		if header != "" {
			r.Header.Set(UserHeader, header)
		}
		r.Header.Set("Range", "bytes=2-5")
		out := httptest.NewRecorder()
		manager.Handler().ServeHTTP(out, r)
		if out.Code != want {
			t.Fatal(out.Code, out.Body)
		}
		return out
	}
	out := call("GET", "&userId=alice", "", 206)
	if out.Body.String() != "2345" || !strings.Contains(out.Header().Get("Cache-Control"), "immutable") {
		t.Fatal(out.Header(), out.Body)
	}
	out = call("HEAD", "", "alice", 206)
	if out.Body.Len() != 0 {
		t.Fatal(out.Body)
	}
	call("GET", "&userId=bob", "alice", 400)
	call("GET", "", "", 400)
	call("GET", "&userId=bob", "", 503)
	call("POST", "&userId=alice", "", 405)
	if calls != 2 {
		t.Fatal("unexpected Host calls", calls)
	}
}
