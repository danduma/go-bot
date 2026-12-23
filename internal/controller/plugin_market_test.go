package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kami/internal/config"
	"kami/plugin"
)

func TestControllerOnlyProxiesPluginListAndOperations(t *testing.T) {
	calls := 0
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get(UserHeader) != "" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error(r.Header)
		}
		if r.URL.Path != plugin.SettingsPath && !strings.HasPrefix(r.URL.Path, plugin.SettingsPath+"/") {
			t.Error("Controller attempted internal catalog delivery", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hostOwned":true}`))
	}))
	defer host.Close()
	manager := New(config.Default(), nil, &memoryStore{records: map[string]Account{"alice": {DesiredState: running, HostID: "a", HostEndpoint: host.URL, HostToken: "fixture"}}})
	manager.PluginCatalogURL = "http://invalid.example/not-fetched-by-controller"
	for _, request := range []struct{ method, path, body string }{{"GET", plugin.SettingsPath, ""}, {"GET", plugin.SettingsPath + "?refresh=true", ""}, {"POST", plugin.SettingsPath + "/packages", `{"pluginId":"fixture"}`}} {
		out := controllerCall(manager, request.method, request.path, "alice", request.body)
		if out.Code != 200 || out.Body.String() != `{"hostOwned":true}` {
			t.Fatal(out.Code, out.Body)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	spec := manager.spec("alice", Account{})
	if spec.Environment["KAMI_PLUGIN_CATALOG_URL"] != manager.PluginCatalogURL {
		t.Fatal("catalog deployment URL was not passed to Host")
	}
	if out := controllerCall(manager, "PUT", "/internal/host/plugins/catalog", "alice", `[]`); out.Code != 404 {
		t.Fatal(out.Code)
	}
}
