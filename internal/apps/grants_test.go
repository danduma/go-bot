package apps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// importApp installs an App like the market does.
func importApp(t *testing.T, s *Store, manifest string, files map[string]string) App {
	t.Helper()
	project := writeTree(t, t.TempDir(), map[string]string{"kami.json": manifest})
	writeTree(t, project, files)
	built := writeTree(t, filepath.Join(t.TempDir(), "dist"), map[string]string{"index.html": "<h1>Weather</h1>", "kami.json": manifest})
	app, err := s.Import(t.Context(), "Weather", "other", project, built, nil)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// grantedTo is what the Host decides: the owner's own Apps need no grant.
func grantedTo(s *Store, granted func(Grants) bool) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, id string) (bool, error) {
		market, err := s.FromMarket(ctx, id)
		if err != nil || !market {
			return err == nil, err
		}
		grants, err := s.Grants(ctx, id)
		return granted(grants), err
	}
}

func allowGrants(t *testing.T, s *Store, id string, grants Grants) {
	t.Helper()
	if _, err := s.SaveGrants(t.Context(), id, grants); err != nil {
		t.Fatal(err)
	}
}

func TestGrantsBeginEmptyAndAreKept(t *testing.T) {
	root := t.TempDir()
	s, _ := networkStore(t, root)
	app := importApp(t, s, `{"network":["https://api.example/v1"],"jobs":[{"name":"a","script":"a.mjs","everyMinutes":5}]}`, map[string]string{"a.mjs": ""})
	none := Grants{NetworkOrigins: []string{}, Connections: []string{}}
	if got, err := s.Grants(t.Context(), app.ID); err != nil || !reflect.DeepEqual(got, none) {
		t.Fatalf("%+v %v", got, err)
	}
	want := GrantsView{Market: true, DeclaredNetwork: []string{"https://api.example/v1"}, HasJobs: true, Grants: none}
	if got, err := s.GrantsView(t.Context(), app.ID); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}

	told := 0
	s.OnGrantsChanged = func() { told++ }
	changes := recordChanges(s)
	want.Grants = Grants{AllowAsk: true, AllowJobs: true, AllowConnectionWrites: true,
		NetworkOrigins: []string{"http://home.test", "https://home.test", "http://192.168.1.50:8123", "http://[fd12::1]:81"}, Connections: []string{"mail", "gone"}}
	got, err := s.SaveGrants(t.Context(), app.ID, Grants{AllowAsk: true, AllowJobs: true, AllowConnectionWrites: true,
		NetworkOrigins: []string{" HTTP://Home.Test:80/ ", "https://home.test:443", "http://192.168.1.50:8123", "http://home.test", "http://[FD12::1]:81"},
		Connections:    []string{"mail", " mail ", "", "gone"}})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	if told != 1 || len(changes()) != 0 {
		t.Fatalf("told %d times", told)
	}
	for _, origin := range []string{"", "home.test", "ftp://home.test", "http://home.test/path", "http://home.test?a=b", "http://me@home.test"} {
		if _, err := s.SaveGrants(t.Context(), app.ID, Grants{NetworkOrigins: []string{origin}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", origin, err)
		}
	}
	if told != 1 {
		t.Error("a refused change was told")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = networkStore(t, root)
	if got, err := s.GrantsView(t.Context(), app.ID); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("after a restart: %+v %v", got, err)
	}

	// An update from the market keeps them.
	next := writeTree(t, t.TempDir(), map[string]string{"project/a.mjs": "", "app/index.html": "two"})
	if _, err := s.Replace(t.Context(), app.ID, filepath.Join(next, "project"), filepath.Join(next, "app"), nil); err != nil {
		t.Fatal(err)
	}
	want.DeclaredNetwork, want.HasJobs = []string{}, false
	if got, err := s.GrantsView(t.Context(), app.ID); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("after an update: %+v %v", got, err)
	}
	if err := s.Delete(t.Context(), app.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.db.QueryRow("SELECT count(*) FROM app_grants").Scan(&left); err != nil || left != 0 {
		t.Fatal(left, err)
	}
	for _, id := range []string{app.ID, "missing"} {
		_, read := s.Grants(t.Context(), id)
		_, view := s.GrantsView(t.Context(), id)
		_, save := s.SaveGrants(t.Context(), id, Grants{AllowAsk: true})
		if !errors.Is(read, ErrNotFound) || !errors.Is(view, ErrNotFound) || !errors.Is(save, ErrNotFound) {
			t.Fatal(id, read, view, save)
		}
	}
}

func TestGrantsWorkWithABrokenManifest(t *testing.T) {
	s, _ := testStore(t)
	for _, manifest := range []string{`{"network":`, `{"network":7,"jobs":7}`} {
		app := importApp(t, s, manifest, nil)
		view, err := s.SaveGrants(t.Context(), app.ID, Grants{AllowAsk: true})
		if err != nil || !view.AllowAsk || view.HasJobs || view.DeclaredNetwork == nil || len(view.DeclaredNetwork) != 0 {
			t.Fatalf("%s: %+v %v", manifest, view, err)
		}
	}
}

func TestGrantsHTTP(t *testing.T) {
	s, _ := testStore(t)
	app := importApp(t, s, `{}`, nil)
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	path := "/v1/apps/" + app.ID + "/grants"
	const none = `{"market":true,"declaredNetwork":[],"hasJobs":false,"allowAsk":false,"allowJobs":false,"networkOrigins":[],"connections":[],"allowConnectionWrites":false}`
	const some = `{"market":true,"declaredNetwork":[],"hasJobs":false,"allowAsk":true,"allowJobs":false,"networkOrigins":["http://192.168.1.50:8123"],"connections":["mail"],"allowConnectionWrites":true}`
	for _, test := range []struct {
		method, path, body string
		status             int
		answer             string
	}{
		{"GET", path, "", 200, none},
		{"PUT", path, `{"allowAsk":true,"allowJobs":false,"networkOrigins":["http://192.168.1.50:8123/"],"connections":["mail"],"allowConnectionWrites":true}`, 200, some},
		{"GET", path, "", 200, some},
		{"PUT", path, `{"networkOrigins":["http://192.168.1.50/admin"]}`, 400, ""},
		{"PUT", path, `{"allowEverything":true}`, 400, ""},
		{"GET", path, "", 200, some},
		{"PUT", path, `{}`, 200, none},
		{"GET", "/v1/apps/00000000-0000-4000-8000-000000000000/grants", "", 404, ""},
		{"PUT", "/v1/apps/00000000-0000-4000-8000-000000000000/grants", `{}`, 404, ""},
	} {
		if status, answer := call(test.method, test.path, test.body); status != test.status || test.answer != "" && answer != test.answer {
			t.Errorf("%s %s %s: %d %s", test.method, test.path, test.body, status, answer)
		}
	}
}

func TestGrantsAppTellsItsOrigin(t *testing.T) {
	s, _ := testStore(t)
	own, old, market := newTestApp(t, s), newTestApp(t, s), importApp(t, s, `{}`, nil)
	s.LegacyMarket = func(id string) bool { return id == old.ID }
	if !market.Market {
		t.Error("the answer to an installation does not say it")
	}
	list, err := s.List(t.Context())
	if err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}
	for _, listed := range list {
		got, err := s.Get(t.Context(), listed.ID)
		if err != nil {
			t.Fatal(err)
		}
		// Clients send the whole App back; what they say about its origin changes nothing.
		claim := got
		claim.Market = !got.Market
		updated, err := s.Update(t.Context(), claim)
		if err != nil {
			t.Fatal(err)
		}
		for _, app := range []App{listed, got, updated} {
			raw, _ := json.Marshal(app)
			var fields map[string]any
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			if value, there := fields["market"]; there != (app.ID != own.ID) || there && value != true {
				t.Errorf("%s", raw)
			}
		}
	}
}

func TestGrantsAreNotForJobs(t *testing.T) {
	f := newJobFixture(t, func(context.Context, JobProcess) error { return nil })
	app := importApp(t, f.store, `{}`, nil)
	f.start()
	f.service.sessions["secret"] = JobProcess{App: app.ID}
	for _, path := range []string{"/app/grants", "/app/records/../grants", "/app/records%2f..%2fgrants", "/app/tile/%2e%2e/grants"} {
		r := httptest.NewRequest("PUT", path, strings.NewReader(`{"allowAsk":true}`))
		r.Header.Set("X-Kami-Session", "secret")
		w := httptest.NewRecorder()
		f.service.SocketHandler().ServeHTTP(w, r)
		if w.Code == http.StatusOK {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if grants, err := f.store.Grants(t.Context(), app.ID); err != nil || grants.AllowAsk {
		t.Fatal(grants, err)
	}
}
