package controller

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"kami/internal/config"
)

// Two Cache-Control headers count together, so a Controller default beside the
// Host's answer would stop clients from keeping build files.
func TestBuildFilesKeepTheHostsCachePolicyThroughTheProxy(t *testing.T) {
	const forever = "private, max-age=31536000, immutable"
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/missing.js"):
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
		case strings.HasSuffix(r.URL.Path, "/silent.js"), strings.HasSuffix(r.URL.Path, "/current"):
		default:
			w.Header().Set("Cache-Control", forever)
		}
	}))
	defer host.Close()
	store := &memoryStore{records: map[string]Account{"alice": {DesiredState: running, HostID: "a", HostEndpoint: host.URL, HostToken: "alice-token"}}}
	manager := New(config.Default(), nil, store)
	signIn, err := OpenSession(t.Context(), store, "alice")
	if err != nil {
		t.Fatal(err)
	}
	app := "/v1/apps/" + uuid.NewString()
	page := app + "/app/" + signIn.AppAccess
	for _, tc := range []struct {
		path, user string
		status     int
		want       string
	}{
		{app + "/builds/b1/files/assets/main.js", "alice", 200, forever},
		{page + "/builds/b1/files/assets/main.js", "", 200, forever},
		{app + "/builds/b1/files/missing.js", "alice", 404, "no-store"},
		{app + "/builds/b1/files/silent.js", "alice", 200, "no-store"},
		{app + "/builds/current", "alice", 200, "no-store"},
		{app + "/builds/b1/files/main.js", "", 401, "no-store"},
	} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+tc.path, nil)
		if tc.user != "" {
			r.Header.Set(UserHeader, tc.user)
		}
		out := httptest.NewRecorder()
		signedIn(manager).ServeHTTP(out, r)
		if got := out.Header().Values("Cache-Control"); out.Code != tc.status || !slices.Equal(got, []string{tc.want}) {
			t.Errorf("%s: %d %q, want %d %q", tc.path, out.Code, got, tc.status, tc.want)
		}
	}
	// Other answers keep the Controller's private default, whatever the Host says.
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+app+"/records/trips", nil)
	r.Header.Set(UserHeader, "alice")
	out := httptest.NewRecorder()
	signedIn(manager).ServeHTTP(out, r)
	if !slices.Contains(out.Header().Values("Cache-Control"), "no-store") {
		t.Error("private data may be stored", out.Header())
	}
}
