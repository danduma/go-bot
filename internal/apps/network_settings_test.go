package apps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"kami/internal/credentials"
)

// networkStore opens an App database with a real credential store beside it.
func networkStore(t *testing.T, root string) (*Store, *credentials.Store) {
	t.Helper()
	s, err := Open(filepath.Join(root, "apps.sqlite"), filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := credentials.Open(filepath.Join(root, credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s.UseKeys(keys)
	t.Cleanup(func() { s.Close(); keys.Close() })
	return s, keys
}

func networkCall(t *testing.T, s *Store, method, path, body string, want int) string {
	t.Helper()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	if w.Code != want {
		t.Fatalf("%s %s: HTTP %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	return strings.TrimSpace(w.Body.String())
}

func storedKeys(t *testing.T, keys *credentials.Store) []string {
	t.Helper()
	records, err := keys.ListRecords()
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, record := range records {
		out = append(out, record.Key)
	}
	return out
}

func TestOwnerChoosesPerAppAndAddress(t *testing.T) {
	root := t.TempDir()
	s, _ := networkStore(t, root)
	one, two := newTestApp(t, s), newTestApp(t, s)
	path := "/v1/apps/" + one.ID
	if got := networkCall(t, s, "GET", path+"/fetch-permissions", "", 200); got != `{"addresses":[]}` {
		t.Fatal(got)
	}
	for _, app := range []App{one, two} {
		networkCall(t, s, "PUT", "/v1/apps/"+app.ID+"/fetch-keys/calendar", `{"address":"HTTPS://Calendar.example:443/","header":"Authorization","value":"Bearer synthetic"}`, 200)
	}
	got := networkCall(t, s, "PUT", path+"/fetch-keys/lights", `{"address":"http://192.168.77.20:8080","header":"X-Api-Key","value":"synthetic"}`, 200)
	if got != `{"addresses":[{"address":"http://192.168.77.20:8080","allowChanges":false},{"address":"https://calendar.example","allowChanges":false}]}` {
		t.Fatal("a new address is not listed as asking:", got)
	}
	got = networkCall(t, s, "PUT", path+"/fetch-permissions", `{"address":"https://calendar.example","allowChanges":true}`, 200)
	if strings.Contains(got, "synthetic") || !strings.Contains(got, `{"address":"https://calendar.example","allowChanges":true}`) {
		t.Fatal(got)
	}
	for body, want := range map[string]int{
		`{"address":"https://other.example","allowChanges":true}`:                           404,
		`{"address":"https://calendar.example/only/this","allowChanges":true}`:              400,
		`{"address":"https://calendar.example"}`:                                            400,
		`{"address":"https://calendar.example","allowChanges":true,"app":"` + two.ID + `"}`: 400,
	} {
		networkCall(t, s, "PUT", path+"/fetch-permissions", body, want)
	}
	allowed := func(s *Store, app App, address string, want bool) {
		t.Helper()
		if got, err := s.ChangesAllowed(t.Context(), app.ID, address); err != nil || got != want {
			t.Fatalf("%s: allowed %v, %v; want %v", address, got, err, want)
		}
	}
	allowed(s, one, "https://calendar.example", true)
	allowed(s, one, "http://192.168.77.20:8080", false)
	allowed(s, one, "http://calendar.example", false)
	allowed(s, two, "https://calendar.example", false)

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = networkStore(t, root)
	allowed(s, one, "https://calendar.example", true)
	key, err := s.FetchKey(t.Context(), one.ID, "calendar")
	if err != nil || key != (FetchKey{Address: "https://calendar.example", Header: "Authorization", Value: "Bearer synthetic"}) {
		t.Fatal("key after a restart:", key, err)
	}
	networkCall(t, s, "PUT", path+"/fetch-permissions", `{"address":"https://calendar.example","allowChanges":false}`, 200)
	allowed(s, one, "https://calendar.example", false)
}

func TestKeysStayWithTheirAppAndAddress(t *testing.T) {
	s, keys := networkStore(t, t.TempDir())
	one, two := newTestApp(t, s), newTestApp(t, s)
	save := func(app App, address, value string) {
		t.Helper()
		if err := s.SaveFetchKey(t.Context(), app.ID, "calendar", FetchKey{Address: address, Header: "X-Api-Key", Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	save(one, "https://calendar.example", "first")
	if _, err := s.FetchKey(t.Context(), two.ID, "calendar"); !errors.Is(err, ErrNotFound) {
		t.Fatal("another app got the key:", err)
	}
	save(two, "https://calendar.example", "second")
	if err := s.SetFetchPermission(t.Context(), one.ID, FetchPermission{Address: "https://calendar.example", AllowChanges: true}); err != nil {
		t.Fatal(err)
	}
	save(one, "https://calendar.example", "renewed")
	if allowed, err := s.ChangesAllowed(t.Context(), one.ID, "https://calendar.example"); err != nil || !allowed {
		t.Fatal("a renewed key lost the owner's choice:", allowed, err)
	}
	if got := storedKeys(t, keys); len(got) != 2 {
		t.Fatal("the replaced value was kept:", got)
	}
	// The address changes and comes back: the choice was for the first key there.
	save(one, "https://other.example", "moved")
	save(one, "https://calendar.example", "back")
	if allowed, err := s.ChangesAllowed(t.Context(), one.ID, "https://calendar.example"); err != nil || allowed {
		t.Fatal("a new address is allowed without asking:", allowed, err)
	}
	for _, bad := range []FetchKey{
		{Address: "ftp://calendar.example", Header: "X-Api-Key", Value: "v"},
		{Address: "https://calendar.example/path", Header: "X-Api-Key", Value: "v"},
		{Address: "https://calendar.example", Header: "Host", Value: "v"},
		{Address: "https://calendar.example", Header: "X Key", Value: "v"},
		{Address: "https://calendar.example", Header: "X-Api-Key", Value: "v\r\nX-Other: 1"},
		{Address: "https://calendar.example", Header: "X-Api-Key"},
	} {
		if err := s.SaveFetchKey(t.Context(), one.ID, "calendar", bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if err := s.SaveFetchKey(t.Context(), "6d1f3c1e-0000-4000-8000-000000000000", "calendar", FetchKey{Address: "https://calendar.example", Header: "X-Api-Key", Value: "v"}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	networkCall(t, s, "DELETE", "/v1/apps/"+one.ID+"/fetch-keys/calendar", "", 200)
	networkCall(t, s, "DELETE", "/v1/apps/"+one.ID+"/fetch-keys/calendar", "", 404)
	if got := storedKeys(t, keys); len(got) != 1 || !strings.HasPrefix(got[0], keyPrefix(two.ID)) {
		t.Fatal("deleting one key left", got)
	}
	save(one, "https://calendar.example", "last")
	for range 2 {
		if err := s.Delete(t.Context(), one.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := storedKeys(t, keys); len(got) != 1 || !strings.HasPrefix(got[0], keyPrefix(two.ID)) {
		t.Fatal("deleting an app left", got)
	}
	if key, err := s.FetchKey(t.Context(), two.ID, "calendar"); err != nil || key.Value != "second" {
		t.Fatal("deleting an app took the key of another:", key, err)
	}
}

// The whole path from the owner's menu to the service, with the real stores.
func TestSavedKeyAndChoiceDecideWhatIsSent(t *testing.T) {
	var hits atomic.Int32
	fetch, target, _ := fetchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("X-Api-Key") != "synthetic" {
			t.Errorf("sent key %q", r.Header.Get("X-Api-Key"))
		}
	})
	s, _ := networkStore(t, t.TempDir())
	app := newTestApp(t, s)
	fetch.options.Key, fetch.options.ChangesAllowed = s.FetchKey, s.ChangesAllowed
	if err := s.SaveFetchKey(t.Context(), app.ID, "lights", FetchKey{Address: target, Header: "X-Api-Key", Value: "synthetic"}); err != nil {
		t.Fatal(err)
	}
	send := func(method string) error {
		_, err := fetch.Fetch(context.Background(), app.ID, FetchRequest{URL: target + "/lamp", Method: method, Key: "lights"})
		return err
	}
	if err := send("GET"); err != nil || hits.Load() != 1 {
		t.Fatal("reading:", err, hits.Load())
	}
	// There is no desk here, so a change that has to ask fails instead of waiting.
	if err := send("POST"); !errors.Is(err, ErrFetchApprovalUnavailable) || hits.Load() != 1 {
		t.Fatal("a change was sent without asking:", err, hits.Load())
	}
	if err := s.SetFetchPermission(t.Context(), app.ID, FetchPermission{Address: target, AllowChanges: true}); err != nil {
		t.Fatal(err)
	}
	if err := send("POST"); err != nil || hits.Load() != 2 {
		t.Fatal("an allowed change was not sent:", err, hits.Load())
	}
}

func TestMarketOriginIsSavedWithTheApp(t *testing.T) {
	root := t.TempDir()
	s, _ := networkStore(t, root)
	own := newTestApp(t, s)
	folder := writeTree(t, t.TempDir(), map[string]string{"project/main.js": "one", "app/index.html": "<h1>one</h1>"})
	var early bool
	s.OnChange(func(change Change) { early = early || change.App != own.ID })
	installed, err := s.Import(t.Context(), "Trip", "other", filepath.Join(folder, "project"), filepath.Join(folder, "app"), func(app App) error {
		// A Host that stops here has an app whose installation is not in the settings.
		if market, err := s.FromMarket(t.Context(), app.ID); err != nil || !market || !early {
			t.Errorf("not from the market when it was announced: %v %v %v", market, err, early)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = networkStore(t, root)
	for id, want := range map[string]bool{installed.ID: true, own.ID: false} {
		if market, err := s.FromMarket(t.Context(), id); err != nil || market != want {
			t.Fatal(id, market, err)
		}
	}
	if err := s.Delete(t.Context(), installed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(t.Context(), "Other", "other", filepath.Join(folder, "project"), filepath.Join(folder, "app"), func(App) error { return errors.New("not recorded") }); err == nil {
		t.Fatal("expected failure")
	}
	var left int
	if err := s.db.QueryRow("SELECT count(*) FROM market_apps").Scan(&left); err != nil || left != 0 {
		t.Fatal("origins of removed apps:", left, err)
	}
}

func TestNetworkAddressesComeFromTheLiveBuild(t *testing.T) {
	s, _ := testStore(t)
	app := newTestApp(t, s)
	expect := func(what string, want ...string) {
		t.Helper()
		got, err := s.NetworkAddresses(t.Context(), app.ID)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s: %q, %v; want %q", what, got, err, want)
		}
	}
	manifest := func(address string) string {
		raw, _ := json.Marshal(map[string]any{"name": "Trip", "network": []string{address}})
		return string(raw)
	}
	project := filepath.Join(app.ProjectPath, "kami.json")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(project, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(manifest("https://one.example"))
	expect("a draft")
	publishTree(t, s, app.ID, map[string]string{"index.html": "one"})
	expect("the project's file", "https://one.example")
	write(manifest("https://unpublished.example"))
	expect("an edit that was not published", "https://one.example")
	publishTree(t, s, app.ID, map[string]string{"index.html": "two", "kami.json": manifest("https://two.example")})
	expect("the build's own file", "https://two.example")
	publishTree(t, s, app.ID, map[string]string{"index.html": "three", "kami.json": `{"network":`})
	if got, err := s.NetworkAddresses(t.Context(), app.ID); !errors.Is(err, ErrInvalid) || got != nil {
		t.Fatal("broken file:", got, err)
	}
	if err := os.Remove(project); err != nil {
		t.Fatal(err)
	}
	publishTree(t, s, app.ID, map[string]string{"index.html": "four"})
	expect("no file")
	if _, err := s.NetworkAddresses(t.Context(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
