package controller

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestUserSettingsForwardToHostWithoutControllerPersistence(t *testing.T) {
	paths := []string{"/v1/settings/models", "/v1/settings/models/endpoints", "/v1/settings/web-search", "/v1/settings/image-generation", "/v1/settings/proactive", "/v1/settings/plugins", "/v1/host/plugins/prepare", "/v1/host/plugins/runtime/restart", "/v1/sessions/00000000-0000-4000-8000-000000000001/model"}
	received := 0
	manager := newTestManager(t, "docker", &fakeDriver{}, func(w http.ResponseWriter, r *http.Request) {
		if controlReply(w, r) {
			return
		}
		if r.Header.Get(UserHeader) != "" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("incorrect private proxy headers")
		}
		b, _ := io.ReadAll(r.Body)
		if r.Method == "PUT" && !strings.Contains(string(b), "fixture-secret") {
			t.Error("settings body changed")
		}
		received++
		writeJSON(w, 200, map[string]bool{"hasApiKey": true})
	})
	if err := manager.CreateAccount(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if out := controllerCall(manager, "PUT", "/v1/settings/web-search", "alice", `{"apiKey":"fixture-secret"}`); out.Code != 503 {
		t.Fatal("stopped Host settings unexpectedly edited")
	}
	if err := manager.Ensure(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		method := "PUT"
		if strings.HasPrefix(path, "/v1/host/plugins/") {
			method = "POST"
		}
		out := controllerCall(manager, method, path, "alice", `{"apiKey":"fixture-secret"}`)
		if out.Code != 200 || strings.Contains(out.Body.String(), "fixture-secret") {
			t.Fatalf("%s: %d", path, out.Code)
		}
	}
	if received != len(paths) {
		t.Fatalf("received %d settings requests", received)
	}
	if out := controllerCall(manager, "GET", "/v1/settings/models", "missing", ""); out.Code != 401 {
		t.Fatal("missing account was routed")
	}
}
