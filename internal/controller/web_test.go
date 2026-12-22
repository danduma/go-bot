package controller

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

func TestControllerServesWebRoutesAndLeavesAPIRoutesDistinct(t *testing.T) {
	files := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>Go Bot</title>")},
		"assets/main.js":       {Data: []byte("const page = 'Go Bot'")},
		"manifest.webmanifest": {Data: []byte("{}")},
		"theme-init.js":        {Data: []byte("document.documentElement.dataset.theme = 'light'")},
	}
	handler := (&Manager{}).HandlerWithWeb(WebOptions{Files: files})
	for _, tc := range []struct {
		path, method, mime, cache string
		status                    int
	}{
		{"/", "GET", "text/html", "no-cache", 200},
		{"/plugins", "GET", "text/html", "no-cache", 200},
		{"/tasks", "GET", "text/html", "no-cache", 200},
		{"/settings/companion", "GET", "text/html", "no-cache", 200},
		{"/manifest.webmanifest", "GET", "application/manifest+json", "no-cache", 200},
		{"/icon-192.png", "GET", "text/plain", "", 404},
		{"/teams", "GET", "text/html", "no-cache", 200},
		{"/teams/6c265cac-35e2-471a-80e1-45e066a909be", "GET", "text/html", "no-cache", 200},
		{"/teams/not-an-id", "GET", "text/plain", "", 404},
		{"/spaces", "GET", "text/html", "no-cache", 200},
		{"/spaces/6c265cac-35e2-471a-80e1-45e066a909be", "GET", "text/html", "no-cache", 200},
		{"/spaces/not-an-id", "GET", "text/plain", "", 404},
		{"/settings/proactive", "GET", "text/html", "no-cache", 200},
		{"/settings/proactive", "HEAD", "text/html", "no-cache", 200},
		{"/plugins/not-a-page", "GET", "text/plain", "", 404},
		{"/settings/plugins", "GET", "text/plain", "", 404},
		{"/chat/6c265cac-35e2-471a-80e1-45e066a909be", "GET", "text/html", "no-cache", 200},
		{"/", "HEAD", "text/html", "no-cache", 200},
		{"/assets/main.js", "GET", "javascript", "immutable", 200},
		{"/theme-init.js", "GET", "javascript", "no-cache", 200},
		{"/theme-init.js", "HEAD", "javascript", "no-cache", 200},
		{"/assets/no.js", "GET", "text/plain", "", 404},
		{"/chat/not-an-id", "GET", "text/plain", "", 404},
		{"/v1/unknown", "GET", "text/plain", "no-store", 404},
		{"/", "POST", "text/plain", "", 404},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, "http://127.0.0.1:8080"+tc.path, nil)
		handler.ServeHTTP(w, r)
		if tc.mime == "text/html" && !slices.Contains(strings.Split(w.Header().Get("Content-Security-Policy"), "; "), "img-src 'self' blob: data:") {
			t.Errorf("%s %s: policy blocks chat image blob URLs", tc.method, tc.path)
		}
		if tc.mime == "text/html" {
			policy := w.Header().Get("Content-Security-Policy")
			for _, directive := range []string{"script-src 'self' 'unsafe-eval' 'wasm-unsafe-eval' data: blob:", "media-src 'self' blob: data:", "font-src 'self' blob: data:", "connect-src 'self' blob: data:", "worker-src 'self' blob: data:"} {
				if !slices.Contains(strings.Split(policy, "; "), directive) {
					t.Errorf("%s %s: inherited shell policy blocks Space capability %s", tc.method, tc.path, directive)
				}
			}
		}
		if w.Code != tc.status || !strings.Contains(w.Header().Get("Content-Type"), tc.mime) ||
			!strings.Contains(w.Header().Get("Cache-Control"), tc.cache) || (tc.method == "HEAD" && w.Body.Len() != 0) {
			t.Errorf("%s %s: status %d headers %v body %q", tc.method, tc.path, w.Code, w.Header(), w.Body.String())
		}
	}
}

func TestControllerAcceptsBrowserOriginsAndPreflights(t *testing.T) {
	handler := (&Manager{}).Handler()
	for _, origin := range []string{"", "null", "http://localhost:5173", "https://other.example"} {
		for _, method := range []string{http.MethodOptions, http.MethodPost, http.MethodDelete} {
			r := httptest.NewRequest(method, "http://localhost:8080/v1/sessions", nil)
			r.Header.Set("Origin", origin)
			r.Header.Set("Sec-Fetch-Site", "cross-site")
			r.Header.Set("Access-Control-Request-Headers", "authorization, x-user-id, x-test-header")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			want := http.StatusBadRequest // Normal account validation still runs.
			if method == http.MethodOptions {
				want = http.StatusNoContent
			}
			if w.Code != want || w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Headers") != "authorization, x-user-id, x-test-header" {
				t.Fatal(origin, method, w.Code, w.Header(), w.Body.String())
			}
		}
	}
}

func TestControllerRoutesHostFilesAndDescribesAccountStorage(t *testing.T) {
	for _, test := range []struct{ provider, storage, kind, source string }{
		{"docker", "container", "docker-volume", "go-bot-alice-data"},
		{"eci", "nas", "nas", "/go-bot/alice"},
		{"eci", "container", "instance", ""},
	} {
		t.Run(test.provider+"/"+test.storage, func(t *testing.T) {
			manager := newTestManager(t, test.provider, &fakeDriver{}, func(w http.ResponseWriter, r *http.Request) {
				if controlReply(w, r) {
					return
				}
				if r.Method != http.MethodGet || r.URL.Path != hostFilesPath || r.URL.Query().Get("path") != ".dsh" ||
					r.URL.Query().Get("offset") != "200" || r.Header.Get(UserHeader) != "" ||
					!strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
					t.Errorf("unexpected forwarded request: %s %s", r.Method, r.URL)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"rootPath":"/root/harness","path":".dsh","files":[]}`))
			})
			manager.Config.Storage.Type = test.storage
			if err := manager.CreateAccount(t.Context(), "alice"); err != nil {
				t.Fatal(err)
			}
			if err := manager.Ensure(t.Context(), "alice"); err != nil {
				t.Fatal(err)
			}
			path := hostFilesPath + "?path=.dsh&offset=200"
			out := controllerCall(manager, http.MethodGet, path, "alice", "")
			if out.Code != http.StatusOK || out.Header().Get(hostStorageHeader) != test.kind ||
				out.Header().Get(hostStorageSourceHeader) != test.source || !strings.Contains(out.Body.String(), `"rootPath":"/root/harness"`) {
				t.Fatalf("status %d, headers %v, body %s", out.Code, out.Header(), out.Body)
			}
			if got := controllerCall(manager, http.MethodGet, path, "unknown", "").Code; got != http.StatusNotFound {
				t.Fatalf("unknown account status: %d", got)
			}
			if got := controllerCall(manager, http.MethodDelete, path, "alice", "").Code; got != http.StatusNotFound {
				t.Fatalf("write status: %d", got)
			}
		})
	}
}

func TestWebControllerRoutesChatRequestsToFakeECIInstance(t *testing.T) {
	const id = "6c265cac-35e2-471a-80e1-45e066a909be"
	const origin = "https://controller.example.org:8443"
	driver := &fakeDriver{provider: "eci"}
	var seenMu sync.Mutex
	var seen []string
	manager := newTestManager(t, "eci", driver, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("internal Host authorization missing")
		}
		if controlReply(w, r) {
			return
		}
		seenMu.Lock()
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		seenMu.Unlock()
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"sessionId":"` + id + `"}`))
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("id: 5\nevent: session\ndata: {}\n\n"))
			w.(http.Flusher).Flush()
		}
	})
	if err := manager.CreateAccount(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}

	if err := manager.Ensure(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"index.html": {Data: []byte("<title>Go Bot</title>")}}
	handler := manager.HandlerWithWeb(WebOptions{Files: files})
	for _, call := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/", 200},
		{"POST", "/v1/sessions", 201},
		{"GET", "/v1/sessions/" + id + "/stream?after=4", 200},
		{"DELETE", "/v1/sessions/" + id, 204},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(call.method, "http://127.0.0.1:8080"+call.path, nil)
		req.Host = "controller.example.org:8443"
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set(UserHeader, "alice")
		handler.ServeHTTP(w, req)
		if w.Code != call.status {
			t.Fatalf("%s %s returned %d: %s", call.method, call.path, w.Code, w.Body.String())
		}
	}
	seenMu.Lock()
	defer seenMu.Unlock()
	if len(driver.specs) != 1 || !slices.Equal(seen, []string{
		"POST /v1/sessions", "GET /v1/sessions/" + id + "/stream?after=4", "DELETE /v1/sessions/" + id,
	}) {
		t.Fatalf("requests routed to fake ECI: %v, created=%d", seen, len(driver.specs))
	}
}
