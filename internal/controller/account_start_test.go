package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLegacyAccountDoesNotBlockControllerOrOtherAccounts(t *testing.T) {
	driver := &fakeDriver{}
	manager := newTestManager(t, "docker", driver, func(w http.ResponseWriter, r *http.Request) {
		if controlReply(w, r) {
			return
		}
		if r.URL.Path == "/internal/host/sessions/main" {
			writeJSON(w, 200, map[string]string{"mainSessionId": "00000000-0000-4000-8000-000000000001"})
			return
		}
		t.Errorf("unexpected Host request: %s", r.URL.Path)
	})
	store := manager.Store.(*memoryStore)
	legacy := Account{DesiredState: running, HostID: "old-host", HostToken: "preserved-token", HostEndpoint: driver.endpoint}
	store.records["legacy"] = legacy
	store.startErrors = map[string]error{"legacy": ErrLegacyAccountSettings}
	handler := manager.HandlerWithWeb(WebOptions{Files: fstest.MapFS{"index.html": {Data: []byte("Kami")}}})
	for _, path := range []string{"/", "/readyz"} {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, httptest.NewRequest("GET", path, nil))
		if out.Code != 200 {
			t.Fatalf("%s: %d", path, out.Code)
		}
	}
	for _, path := range []string{"/v1/host/start", "/v1/settings/models"} {
		method := "GET"
		if path == "/v1/host/start" {
			method = "POST"
		}
		out := controllerCall(manager, method, path, "legacy", "")
		if out.Code != 409 || !strings.Contains(out.Body.String(), "legacy_account_settings") {
			t.Fatalf("%s: %d %s", path, out.Code, out.Body)
		}
	}
	if len(driver.instances) != 0 || len(driver.specs) != 0 {
		t.Fatal("legacy account created or resumed compute")
	}
	if got, _ := store.Get(t.Context(), "legacy"); got != legacy {
		t.Fatal("opening legacy account modified its infrastructure record")
	}
	if out := controllerCall(manager, "GET", "/v1/host", "legacy", ""); out.Code != 200 {
		t.Fatal("legacy Host status is unavailable")
	}
	if out := controllerCall(manager, "POST", "/v1/accounts", "", `{"userId":"fresh","password":"fixture password"}`); out.Code != 201 {
		t.Fatal("legacy account prevented new account creation")
	}
	if out := controllerCall(manager, "POST", "/v1/host/start", "fresh", ""); out.Code != 200 {
		t.Fatalf("fresh account cannot start: %d %s", out.Code, out.Body)
	}
	if out := controllerCall(manager, "POST", "/v1/host/start", "missing", ""); out.Code != 401 {
		t.Fatal("missing account no longer returns 404")
	}
	if out := controllerCall(manager, "POST", "/v1/host/stop", "legacy", ""); out.Code != 204 {
		t.Fatalf("legacy Host cannot be stopped: %d %s", out.Code, out.Body)
	}
}

func TestAccountSettingsCheckFailureDoesNotStartHost(t *testing.T) {
	driver := &fakeDriver{}
	manager := newTestManager(t, "docker", driver, nil)
	if err := manager.CreateAccount(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	errUnavailable := errors.New("settings metadata unavailable")
	manager.Store.(*memoryStore).startErrors = map[string]error{"alice": errUnavailable}
	if err := manager.Ensure(context.Background(), "alice"); !errors.Is(err, errUnavailable) {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(driver.instances) != 0 {
		t.Fatal("metadata failure created compute")
	}
}
