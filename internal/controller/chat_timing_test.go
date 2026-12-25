package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kami/internal/config"
)

func TestChatTimingsGoToTheAccountsOwnHost(t *testing.T) {
	const timing = `{"client":"web","kind":"plain","end":"finished","bubble":12}`
	var received []string
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received = append(received, r.Method+" "+r.URL.Path+" "+string(body))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer host.Close()
	manager := New(config.Default(), nil, &memoryStore{records: map[string]Account{"alice": {DesiredState: running, HostID: "host", HostEndpoint: host.URL, HostToken: "token"}}})
	send := func(handler http.Handler, method string) int {
		request := httptest.NewRequest(method, chatTimingsPath, strings.NewReader(timing))
		request.Header.Set(UserHeader, "alice")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	if code := send(signedIn(manager), http.MethodPost); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if code := send(manager.Handler(), http.MethodPost); code != http.StatusUnauthorized {
		t.Fatal("without signing in:", code)
	}
	if code := send(signedIn(manager), http.MethodGet); code != http.StatusNotFound {
		t.Fatal(code)
	}
	if len(received) != 1 || received[0] != "POST "+chatTimingsPath+" "+timing {
		t.Fatal(received)
	}
}
