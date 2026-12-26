package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kami/internal/config"
)

func TestTopicRoutesUseTheSignedInOwnersHost(t *testing.T) {
	type received struct{ owner, method, uri, body, authorization, user, cookie string }
	calls := make(chan received, 1)
	store := &memoryStore{records: map[string]Account{}}
	manager := New(config.Default(), nil, store)
	sessions := map[string]SignIn{}
	for _, owner := range []string{"alice", "bob"} {
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			calls <- received{owner, r.Method, r.URL.RequestURI(), string(body), r.Header.Get("Authorization"), r.Header.Get(UserHeader), r.Header.Get("Cookie")}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"request_changed"}`))
		}))
		t.Cleanup(host.Close)
		store.records[owner] = Account{DesiredState: running, HostID: owner, HostEndpoint: host.URL, HostToken: owner + "-host-token"}
		signIn, err := OpenSession(t.Context(), store, owner)
		if err != nil {
			t.Fatal(err)
		}
		sessions[owner] = signIn
	}
	for _, route := range []struct{ name, method, path, body string }{
		{"list", "GET", "/v1/topics?archived=true", ""},
		{"create", "POST", "/v1/topics", `{"title":"Travel"}`},
		{"rename", "PATCH", "/v1/topics/travel", `{"title":"Trips"}`},
		{"restore", "PATCH", "/v1/topics/travel", `{"archived":false}`},
		{"archive", "DELETE", "/v1/topics/travel", ""},
		{"pause duty", "PATCH", "/v1/topics/travel/duties/watch-fares", `{"paused":true}`},
		{"remove duty", "DELETE", "/v1/topics/travel/duties/%E6%AF%8F%E5%91%A8", ""},
		{"memory", "GET", "/v1/memory", ""},
		{"edit note", "PUT", "/v1/memory/notes?path=people%2Fanna.md", `{"text":"Anna","revision":"r1"}`},
		{"promote", "POST", "/v1/topics", `{"title":"Travel","sessionId":"00000000-0000-4000-8000-000000000001"}`},
		{"move", "PATCH", "/v1/sessions/00000000-0000-4000-8000-000000000001", `{"topic":"travel"}`},
		{"read", "PUT", "/v1/sessions/00000000-0000-4000-8000-000000000001/read", `{"seq":4}`},
	} {
		t.Run(route.name, func(t *testing.T) {
			for _, owner := range []string{"alice", "bob"} {
				for _, browser := range []bool{false, true} {
					r := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
					r.Header.Set("Content-Type", "application/json")
					r.Header.Set(UserHeader, owner)
					if browser {
						r.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessions[owner].Token})
					} else {
						r.Header.Set("Authorization", "Bearer "+sessions[owner].Token)
					}
					out := httptest.NewRecorder()
					manager.Handler().ServeHTTP(out, r)
					if out.Code != http.StatusConflict || out.Body.String() != `{"error":"request_changed"}` {
						t.Fatalf("%s browser=%t: %d %s", owner, browser, out.Code, out.Body)
					}
					select {
					case got := <-calls:
						want := received{owner, route.method, route.path, route.body, "Bearer " + owner + "-host-token", "", ""}
						if got != want {
							t.Fatalf("forwarded: %+v, want %+v", got, want)
						}
					default:
						t.Fatal("request did not reach the Host")
					}
				}
				for _, credential := range []struct{ token, user string }{
					{"", owner},
					{"invalid", owner},
					{sessions[owner].AppAccess, owner},
					{sessions[owner].Token, "someone-else"},
				} {
					r := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
					query := r.URL.Query()
					query.Set("access", sessions[owner].AppAccess)
					r.URL.RawQuery = query.Encode()
					r.Header.Set(UserHeader, credential.user)
					if credential.token != "" {
						r.Header.Set("Authorization", "Bearer "+credential.token)
					}
					out := httptest.NewRecorder()
					manager.Handler().ServeHTTP(out, r)
					if out.Code != http.StatusUnauthorized {
						t.Fatalf("without an owner session: %d %s", out.Code, out.Body)
					}
					select {
					case got := <-calls:
						t.Fatalf("unauthenticated request reached Host: %+v", got)
					default:
					}
				}
			}
		})
	}
}
