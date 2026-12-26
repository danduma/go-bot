package host

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"kami/harness/clock"
	"kami/internal/accountsettings"
	"kami/internal/appmarket"
	"kami/internal/approvals"
	"kami/internal/apps"
	"kami/internal/credentials"
	"kami/internal/httpapi"
	"kami/plugin"
)

// This address is the Host itself, so a request that is let through to it still
// fails at the last check, and these tests never use the network.
const ownAddress = "http://localhost:9"

type appFetchFixture struct {
	t       *testing.T
	store   *apps.Store
	account *accountsettings.Store
	desk    *approvals.Service
	handler http.Handler
	reports chan approvals.Request
}

func newAppFetchFixture(t *testing.T, root string) *appFetchFixture {
	t.Helper()
	fail := func(err error) {
		if err != nil {
			t.Helper()
			t.Fatal(err)
		}
	}
	keys, err := credentials.Open(filepath.Join(root, credentials.Filename), credentials.Options{})
	fail(err)
	t.Cleanup(func() { keys.Close() })
	f := &appFetchFixture{t: t, reports: make(chan approvals.Request, 4)}
	f.store, err = apps.Open(filepath.Join(root, "apps", "apps.sqlite"), filepath.Join(root, "projects"))
	fail(err)
	t.Cleanup(func() { f.store.Close() })
	f.store.UseKeys(keys)
	path := filepath.Join(root, "storages", accountsettings.Filename)
	if f.account, err = accountsettings.Open(path, "alice", keys); err != nil {
		f.account, err = accountsettings.Create(path, accountsettings.New("alice", plugin.Settings{}), keys)
	}
	fail(err)
	f.desk, err = approvals.Open(approvals.Options{Path: filepath.Join(root, "approvals.sqlite"), Report: func(_ context.Context, r approvals.Request) error {
		f.reports <- r
		return nil
	}})
	fail(err)
	t.Cleanup(func() { f.desk.Close(context.Background()) })
	origin := func() approvals.Origin { return approvals.Origin{Chat: f.account.Snapshot().MainSessionID} }
	fetch := newAppFetch(f.store, f.account, f.desk, origin, appNetwork{})
	f.store.LegacyMarket = func(id string) bool { return installedEarlier(f.account, id) }
	market := appmarket.New(t.Context(), f.store, f.account, "http://127.0.0.1/unused")
	t.Cleanup(market.Close)
	f.handler = httpapi.Authenticate("host-token", withAppFetch(fetch, f.store.Handler()))
	fail(f.desk.Start())
	return f
}

func (f *appFetchFixture) call(method, path, body string, want int) string {
	f.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer host-token")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s %s: HTTP %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	return w.Body.String()
}

func (f *appFetchFixture) install(manifest string) apps.App {
	f.t.Helper()
	folder := f.t.TempDir()
	for name, text := range map[string]string{"project/kami.json": manifest, "app/index.html": "<h1>Weather</h1>"} {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	app, err := f.store.Import(f.t.Context(), "Weather", "other", filepath.Join(folder, "project"), filepath.Join(folder, "app"), nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return app
}

func (f *appFetchFixture) own() apps.App {
	f.t.Helper()
	app, err := f.store.Create(f.t.Context(), "Dashboard", "dashboard")
	if err != nil {
		f.t.Fatal(err)
	}
	return app
}

func TestAppFetchAsksInTheMainChatUntilTheOwnerAllowsTheAddress(t *testing.T) {
	root := t.TempDir()
	f := newAppFetchFixture(t, root)
	app := f.own()
	path := "/v1/apps/" + app.ID
	f.call("PUT", path+"/fetch-keys/lights", `{"address":"`+ownAddress+`","header":"X-Api-Key","value":"synthetic"}`, 200)
	change := `{"url":"` + ownAddress + `/lamp","method":"POST","key":"lights"}`
	var pending apps.FetchResult
	raw := f.call("POST", path+"/fetch", change, 202)
	if err := json.Unmarshal([]byte(raw), &pending); err != nil || !pending.Pending || pending.Approval == nil {
		t.Fatal(raw, err)
	}
	if pending.Approval.Chat != f.account.Snapshot().MainSessionID || strings.Contains(raw, "synthetic") {
		t.Fatal("wrong chat, or the key is on the card:", raw)
	}

	// The Host is replaced while the request waits.
	if err := f.desk.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	f = newAppFetchFixture(t, root)
	if _, err := f.desk.Answer(pending.Approval.ID, pending.Approval.Hash, true); err != nil {
		t.Fatal(err)
	}
	timer := clock.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case report := <-f.reports:
		// The approved request was carried out and stopped at the Host's own address.
		if report.ID != pending.Approval.ID || report.State != approvals.Failed || report.Chat != pending.Approval.Chat {
			t.Fatalf("%+v", report)
		}
	case <-timer.C:
		t.Fatal("the approved request was not carried out")
	}

	f.call("PUT", path+"/fetch-permissions", `{"address":"`+ownAddress+`","allowChanges":true}`, 200)
	f.call("POST", path+"/fetch", change, 403) // Not 202: it no longer asks.
	if waiting, err := f.desk.Waiting(); err != nil || len(waiting) != 0 {
		t.Fatal(waiting, err)
	}
	f.call("PUT", path+"/fetch-permissions", `{"address":"`+ownAddress+`","allowChanges":false}`, 200)
	f.call("POST", path+"/fetch", change, 202)
	f.call("POST", "/v1/apps/"+f.own().ID+"/fetch", change, 404) // Another app has no such key.
}

func TestMarketAppFetchFollowsItsInstallation(t *testing.T) {
	f := newAppFetchFixture(t, t.TempDir())
	market := f.install(`{"network":["` + ownAddress + `/listed"]}`)
	own := f.own()
	for _, app := range []apps.App{market, own} {
		f.call("PUT", "/v1/apps/"+app.ID+"/fetch-keys/k", `{"address":"`+ownAddress+`","header":"X-Api-Key","value":"synthetic"}`, 200)
	}
	fetch := func(app apps.App, path, more string, want int) {
		t.Helper()
		f.call("POST", "/v1/apps/"+app.ID+"/fetch", `{"url":"`+ownAddress+path+`","method":"POST","key":"k"`+more+`}`, want)
	}
	fetch(market, "/listed/today", "", 202)
	fetch(market, "/other", "", 403)
	fetch(market, "/other", `,"market":false`, 400)
	fetch(own, "/other", "", 202)

	// The project can be edited by anyone who works on it. The installed list stays.
	if err := os.WriteFile(filepath.Join(market.ProjectPath, "kami.json"), []byte(`{"network":["`+ownAddress+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fetch(market, "/other", "", 403)

	// An app that only the account settings know as installed counts as well.
	if err := f.account.Update(t.Context(), func(d *accountsettings.Data) error {
		d.Apps = map[string]accountsettings.AppInstallation{"older": {AppID: own.ID}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fetch(own, "/other", "", 403)
	f.call("POST", "/v1/apps/6d1f3c1e-0000-4000-8000-000000000000/fetch", `{"url":"https://weather.example"}`, 404)
}

func TestAppFetchRoutesNeedTheHostToken(t *testing.T) {
	f := newAppFetchFixture(t, t.TempDir())
	path := "/v1/apps/" + f.own().ID
	for _, route := range []string{"POST " + path + "/fetch", "GET " + path + "/fetch-permissions", "PUT " + path + "/fetch-permissions", "PUT " + path + "/fetch-keys/k", "DELETE " + path + "/fetch-keys/k"} {
		method, target, _ := strings.Cut(route, " ")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader("{}")))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", route, w.Code)
		}
	}
	f.call("GET", path, "", 200) // The other routes of apps still answer.
}

func TestEveryDocumentedAppFetchRouteExists(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	f, count := newAppFetchFixture(t, t.TempDir()), 0
	app := f.own()
	for path, operations := range document.Paths {
		if !strings.HasPrefix(path, "/v1/apps/{appId}/fetch") {
			continue
		}
		for method := range operations {
			if method == "parameters" {
				continue
			}
			count++
			r := httptest.NewRequest(strings.ToUpper(method), strings.NewReplacer("{appId}", app.ID, "{name}", "missing").Replace(path), strings.NewReader("{}"))
			r.Header.Set("Authorization", "Bearer host-token")
			w := httptest.NewRecorder()
			f.handler.ServeHTTP(w, r)
			// An unknown route answers in plain text.
			if w.Header().Get("Content-Type") != "application/json" {
				t.Errorf("%s %s is documented but not served", method, path)
			}
		}
	}
	if count != 5 {
		t.Errorf("the reference documents %d operations; the handler serves 5", count)
	}
}

func TestContainerPrefixesLeaveOutLoopback(t *testing.T) {
	address := func(text string) net.Addr {
		ip, network, err := net.ParseCIDR(text)
		if err != nil {
			t.Fatal(err)
		}
		return &net.IPNet{IP: ip, Mask: network.Mask}
	}
	got := containerPrefixes([]net.Addr{address("127.0.0.1/8"), address("172.17.0.2/16"), address("::1/128"), address("fd00:17::2/64")})
	want := []netip.Prefix{netip.MustParsePrefix("172.17.0.0/16"), netip.MustParsePrefix("fd00:17::/64")}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}
