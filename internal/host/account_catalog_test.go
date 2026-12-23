package host

import (
	"encoding/json"
	"kami/extensions/catalog"
	"kami/internal/accountsettings"
	"kami/plugin"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testPluginCatalog() []catalog.Entry {
	entries := []catalog.Entry{}
	for _, id := range []string{"agent-browser", "officecli"} {
		name := "@kami/plugin-" + id
		entries = append(entries, catalog.Entry{DefaultEnabled: true, AssetBase: "https://plugins.example/" + id + "-v0.1.0/", CatalogEntry: plugin.CatalogEntry{ID: id, Package: name, Name: id, Version: "0.1.0", Description: plugin.Localized{EN: id, ZH: id}, Icon: catalog.AssetPrefix + id + "/icon.png", License: "MIT", Maintainer: "Fixture"}, Source: plugin.Source{Type: "registry", Spec: name + "@0.1.0"}})
	}
	return entries
}

func TestHostScheduledCatalogPreservesSelectedReleases(t *testing.T) {
	account, _ := hostTestAccount(t)
	entries := testPluginCatalog()
	market := catalog.NewRemote("")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(entries) }))
	defer upstream.Close()
	market.URL = upstream.URL
	deliver := func(next []catalog.Entry) {
		entries = next
		if err := market.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	deliver(entries)
	if err := account.Update(t.Context(), func(d *accountsettings.Data) error {
		for _, e := range entries {
			d.Plugins.Packages[e.Package] = plugin.PackageSelection{CatalogID: e.ID, Version: e.Version, Enabled: true}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := &hostPluginSettings{store: account, market: market}
	get := func(path string) plugin.View {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, path, nil)

		response := httptest.NewRecorder()
		manager.pluginsHTTP(response, request)
		var view plugin.View
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil {
			t.Fatalf("market response: %d %s", response.Code, response.Body)
		}
		return view
	}
	if view := get("/v1/settings/plugins"); len(view.Catalog) != 2 || len(view.Settings.Packages) != 2 {
		t.Fatal("initial catalog or default selections are missing", view)
	}
	next := entries[0]
	next.Version = "0.2.0"
	next.Source.Spec = next.Package + "@0.2.0"
	added := entries[1]
	added.ID, added.Package, added.Name = "mail", "@fixture/mail", "Mail"
	added.Icon = catalog.AssetPrefix + "mail/icon.png"
	added.Source.Spec = "@fixture/mail@0.1.0"
	added.DefaultEnabled = false
	deliver(append(entries, next, added))
	view := get("/v1/settings/plugins?refresh=true")
	if len(view.Catalog) != 3 || view.Catalog[0].Version != "0.2.0" || view.Catalog[2].ID != "mail" {
		t.Fatal("Host directory refresh did not update the Host market view", view)
	}
	resolved, err := manager.resolvePlugins(t.Context(), view.Settings)
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Packages) != 2 || resolved.Packages["@kami/plugin-agent-browser"].Source.Spec != "@kami/plugin-agent-browser@0.2.0" {
		t.Fatal("missing packages must resolve the latest release for recovery", resolved)
	}
	for _, entry := range view.Catalog {
		if entry.Icon != pluginAssetURL(catalog.AssetPrefix+entry.ID+"/icon.png", account.Snapshot().Profile.UserID) {
			t.Fatal("display assets must not contain a version parameter", entry)
		}
	}
}
