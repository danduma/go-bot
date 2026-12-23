package host

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"kami/extensions/catalog"
	"kami/plugin"
)

func TestClientRefreshAndInstallationReadsNeverFetchTheCatalog(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(testPluginCatalog())
	}))
	defer upstream.Close()
	market := catalog.NewRemote(upstream.URL)
	account, _ := hostTestAccount(t)
	manager := &hostPluginSettings{store: account, market: market}
	get := func(want int) {
		t.Helper()
		out := httptest.NewRecorder()
		manager.pluginsHTTP(out, httptest.NewRequest("GET", plugin.SettingsPath+"?refresh=true", nil))
		if out.Code != want {
			t.Fatal(out.Code, out.Body)
		}
	}
	get(503)
	if calls.Load() != 0 {
		t.Fatal("client initialized the catalog")
	}
	if err := market.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		get(200)
		if _, err := manager.marketEntries(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 || len(account.Snapshot().Plugins.Packages) != 0 {
		t.Fatal("reads fetched the directory or changed installation state", calls.Load())
	}
}
