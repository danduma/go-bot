package controller

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

const spaceID = "6c265cac-35e2-471a-80e1-45e066a909be"

func TestControllerAdmitsItsClientsAndRefusesOtherWebsites(t *testing.T) {
	manager := &Manager{AllowedOrigins: []string{"https://app.example.com"}}
	handler := manager.Handler()
	for name, test := range map[string]struct {
		host, origin string
		headers      map[string]string
		allowed      bool
		cors         bool // Another origin, so the browser needs CORS headers.
	}{
		"native or command line client": {host: "127.0.0.1:8080", allowed: true},
		"bundled web page":              {host: "192.168.1.20:8080", origin: "http://192.168.1.20:8080", allowed: true},
		"Tailscale Serve":               {host: "box.tail0000.ts.net:8444", origin: "https://box.tail0000.ts.net:8444", headers: map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-Host": "box.tail0000.ts.net:8444"}, allowed: true},
		"Tailscale Serve on port 443":   {host: "box.tail0000.ts.net", origin: "https://box.tail0000.ts.net", headers: map[string]string{"X-Forwarded-Proto": "https"}, allowed: true},
		"gateway that rewrites Host":    {host: "controller:8080", origin: "https://bot.example.com", headers: map[string]string{"X-Forwarded-Host": "bot.example.com"}, allowed: true},
		"Vite proxy":                    {host: "127.0.0.1:5173", origin: "http://127.0.0.1:5173", allowed: true},
		"loopback development page":     {host: "localhost:8080", origin: "http://127.0.0.1:5173", allowed: true, cors: true},
		"desktop gateway":               {host: "bot.example.com", origin: "https://bot.example.com", allowed: true},
		"configured origin":             {host: "bot.example.com", origin: "https://app.example.com", allowed: true, cors: true},
		"another website":               {host: "127.0.0.1:8080", origin: "https://other.example"},
		"another port of the same host": {host: "192.168.1.20:8080", origin: "http://192.168.1.20:3000"},
		"opaque page":                   {host: "127.0.0.1:8080", origin: "null"},
		"loopback page, remote server":  {host: "bot.example.com", origin: "http://localhost:3000"},
		"lookalike host":                {host: "bot.example.com", origin: "https://bot.example.com.other.example"},
	} {
		for _, method := range []string{http.MethodOptions, http.MethodPost, http.MethodDelete} {
			r := httptest.NewRequest(method, "http://placeholder/v1/sessions", nil)
			r.Host = test.host
			if test.origin != "" {
				r.Header.Set("Origin", test.origin)
			}
			for key, value := range test.headers {
				r.Header.Set(key, value)
			}
			r.Header.Set("Access-Control-Request-Headers", "content-type, x-user-id")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			want := http.StatusForbidden
			if test.allowed {
				want = http.StatusBadRequest // Normal account validation still runs.
				if method == http.MethodOptions {
					want = http.StatusNoContent
				}
			}
			origin := ""
			if test.cors {
				origin = test.origin
			}
			if w.Code != want || w.Header().Get("Access-Control-Allow-Origin") != origin {
				t.Errorf("%s %s: %d, allowed origin %q", name, method, w.Code, w.Header().Get("Access-Control-Allow-Origin"))
			}
			if origin != "" && w.Header().Get("Access-Control-Allow-Headers") != "content-type, x-user-id" {
				t.Errorf("%s %s: preflight headers were not answered", name, method)
			}
		}
	}
	// Creating an account needs no account name, so it is the widest route.
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/v1/accounts", nil)
	r.Header.Set("Origin", "https://other.example")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatal("another website reached account creation", w.Code)
	}
}

func TestSandboxedSpacesReadOnlyTheirPublishedFiles(t *testing.T) {
	handler := (&Manager{Store: &memoryStore{records: map[string]Account{}}}).Handler()
	app := "/v1/spaces/" + spaceID + "/app/alice/assets/main.js"
	upload := "/v1/spaces/" + spaceID + "/assets/" + spaceID + "/content?inline=1&userId=alice"
	for _, test := range []struct {
		method, requested, path string
		allowed                 bool
	}{
		{"GET", "", app, true}, {"HEAD", "", app, true}, {"OPTIONS", "GET", app, true},
		{"GET", "", upload, true}, {"OPTIONS", "GET", upload, true},
		{"OPTIONS", "DELETE", app, false}, {"POST", "", app, false},
		{"POST", "", upload, false}, {"GET", "", "/v1/spaces", false},
		{"GET", "", "/v1/spaces/" + spaceID, false},
	} {
		r := httptest.NewRequest(test.method, "http://127.0.0.1:8080"+test.path, nil)
		r.Header.Set("Origin", "null")
		if test.requested != "" {
			r.Header.Set("Access-Control-Request-Method", test.requested)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if got := w.Code != http.StatusForbidden && w.Header().Get("Access-Control-Allow-Origin") == "*"; got != test.allowed {
			t.Errorf("%s %s (%s): %d %v", test.method, test.path, test.requested, w.Code, w.Header())
		}
	}
}

func TestParseOrigins(t *testing.T) {
	got, err := ParseOrigins(" https://App.example.com/, http://10.0.0.2:3000,")
	if err != nil || !slices.Equal(got, []string{"https://app.example.com", "http://10.0.0.2:3000"}) {
		t.Fatal(got, err)
	}
	for _, value := range []string{"*", "app.example.com", "https://app.example.com/path", "https://user@app.example.com"} {
		if got, err := ParseOrigins(value); err == nil {
			t.Errorf("%q was accepted as %v", value, got)
		}
	}
}
