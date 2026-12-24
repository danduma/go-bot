package controller

import (
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInlineVideoPreservesRange(t *testing.T) {
	m := newTestManager(t, "docker", &fakeDriver{}, func(w http.ResponseWriter, r *http.Request) {
		if controlReply(w, r) {
			return
		}
		if r.Header.Get(UserHeader) != "" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("account routing leaked or Host authorization missing")
		}
		if r.Header.Get("Range") != "bytes=10-19" || r.Header.Get("If-Range") != "video-version" {
			t.Error("range request changed")
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", "bytes 10-19/100")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", "10")
		w.WriteHeader(206)
		if r.Method != "HEAD" {
			_, _ = w.Write([]byte("0123456789"))
		}
	})
	if err := m.CreateAccount(t.Context(), "video-user"); err != nil {
		t.Fatal(err)
	}
	if err := m.Ensure(t.Context(), "video-user"); err != nil {
		t.Fatal(err)
	}
	path := "/v1/sessions/" + uuid.NewString() + "/files/content?inline=1&path=clip.mp4"
	for _, path := range []string{path, "/v1/apps/" + uuid.NewString() + "/assets/" + uuid.NewString() + "/content?inline=1"} {
		for _, method := range []string{"GET", "HEAD"} {
			request := httptest.NewRequest(method, path, nil)
			request.Header.Set(UserHeader, "video-user")
			request.Header.Set("Range", "bytes=10-19")
			request.Header.Set("If-Range", "video-version")
			response := httptest.NewRecorder()
			signedIn(m).ServeHTTP(response, request)
			if response.Code != 206 || response.Header().Get("Content-Range") != "bytes 10-19/100" || response.Header().Get("Accept-Ranges") != "bytes" {
				t.Fatalf("%s: %d %s", method, response.Code, response.Body)
			}
			if method == "HEAD" && response.Body.Len() != 0 {
				t.Fatal("HEAD body")
			}
		}
	}
}

func TestApplicationFilesKeepTheirKeyInRelativeURLs(t *testing.T) {
	m := newTestManager(t, "docker", &fakeDriver{}, func(w http.ResponseWriter, r *http.Request) {
		if controlReply(w, r) {
			return
		}
		if r.Header.Get(UserHeader) != "" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("account leaked or Host token missing")
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Write([]byte("file"))
	})
	if err := m.CreateAccount(t.Context(), "app-user"); err != nil {
		t.Fatal(err)
	}
	if err := m.Ensure(t.Context(), "app-user"); err != nil {
		t.Fatal(err)
	}
	signIn, err := OpenSession(t.Context(), m.Store, "app-user")
	if err != nil {
		t.Fatal(err)
	}
	base := "/v1/apps/" + uuid.NewString() + "/app/" + signIn.AppAccess + "/"
	for _, name := range []string{"assets/main.js", "models/mesh.bin", "images/cover.png"} {
		for _, method := range []string{"GET", "HEAD"} {
			for _, origin := range []string{"", "null", "https://other.example"} {
				w := httptest.NewRecorder()
				r := httptest.NewRequest(method, base+name, nil)
				r.Header.Set("Origin", origin)
				r.Header.Set("Sec-Fetch-Site", "cross-site")
				signedIn(m).ServeHTTP(w, r)
				if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "*" {
					t.Fatal(method, origin, w.Code, w.Body.String())
				}
			}
		}
	}
	for _, method := range []string{"POST", "DELETE"} {
		w := httptest.NewRecorder()
		signedIn(m).ServeHTTP(w, httptest.NewRequest(method, base+"assets/main.js", nil))
		if w.Code != 401 {
			t.Fatal("path routing expanded to mutations", w.Code)
		}
	}
}
