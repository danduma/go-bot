package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kami/internal/config"
)

func TestAgentRoutesReachTheOwnersHost(t *testing.T) {
	var got string
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.RequestURI() + " " + string(body)
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"account_in_use"}`))
	}))
	t.Cleanup(host.Close)
	store := &memoryStore{records: map[string]Account{"alice": {DesiredState: running, HostID: "alice", HostEndpoint: host.URL, HostToken: "host-token"}}}
	manager := New(config.Default(), nil, store)
	signIn, err := OpenSession(t.Context(), store, "alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"GET /v1/agents ", "DELETE /v1/agents/accounts/one?stopActivity=true ", `POST /v1/agents/tasks {"prompt":"x"}`} {
		parts := strings.SplitN(route, " ", 3)
		for _, signedIn := range []bool{false, true} {
			got = ""
			r := httptest.NewRequest(parts[0], parts[1], strings.NewReader(parts[2]))
			if signedIn {
				r.Header.Set("Authorization", "Bearer "+signIn.Token)
			}
			out := httptest.NewRecorder()
			manager.Handler().ServeHTTP(out, r)
			if signedIn && (out.Code != http.StatusConflict || got != route || out.Body.String() != `{"error":"account_in_use"}`) {
				t.Errorf("%s: %d %s, the Host got %q", route, out.Code, out.Body, got)
			}
			if !signedIn && (out.Code != http.StatusUnauthorized || got != "") {
				t.Errorf("%s without a session: %d, the Host got %q", route, out.Code, got)
			}
		}
	}
}
