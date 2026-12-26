package appmarket

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kami/internal/accountsettings"
	"kami/internal/apps"
	"kami/plugin"
)

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, content := range files {
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		_, _ = f.Write([]byte(content))
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func stores(t *testing.T, root string) (*apps.Store, *accountsettings.Store) {
	t.Helper()
	s, err := apps.Open(filepath.Join(root, ".dsh", "apps", "apps.sqlite"), filepath.Join(root, "workspaces", "apps"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	a, err := accountsettings.Create(filepath.Join(root, ".dsh", "account.json"), accountsettings.New("alice", plugin.Settings{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, a
}
func settled(t *testing.T, s *Service, id string) View {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v := s.View()
		if _, ok := v.Installations[id]; ok {
			return v
		}
		if v.Operations[id].State == "failed" {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("installation did not settle")
	return View{}
}
func TestInstallCreatesOrdinaryAppAndPersistsOrigin(t *testing.T) {
	root := t.TempDir()
	store, account := stores(t, root)
	archive := zipBytes(t, map[string]string{"project/package.json": `{"scripts":{"build":"node build.mjs"}}`, "project/src/main.js": "source", "app/index.html": `<h1>Trip</h1><script src="./assets/app.js"></script>`, "app/assets/app.js": "window.bundled=true"})
	var downloads, catalogCalls atomic.Int32
	var server *httptest.Server
	entry := Entry{ID: "trip", Name: Text{"en": "Trip", "zh-CN": "旅行"}, Summary: Text{"en": "Your itinerary"}, Icon: "map", PackageID: "trip-source-commit", Size: int64(len(archive)), Screenshots: []string{"cover.png"}}
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			catalogCalls.Add(1)
			w.Header().Set("ETag", `"one"`)
			_ = json.NewEncoder(w).Encode([]Entry{entry})
		case "/trip.zip":
			downloads.Add(1)
			_, _ = w.Write(archive)
		case "/cover.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("cover"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	entry.PackageURL = server.URL + "/trip.zip"
	entry.SourceURL = server.URL + "/source"
	entry.AssetBase = server.URL + "/"
	s := New(t.Context(), store, account, server.URL+"/catalog.json")
	defer s.Close()
	if err := s.Remote.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err := s.Install("trip", "zh-CN"); err != nil {
			t.Fatal(err)
		}
	}
	v := settled(t, s, "trip")
	installed, ok := v.Installations["trip"]
	if !ok {
		t.Fatal(v)
	}
	app, err := store.Get(t.Context(), installed.AppID)
	if err != nil || !app.Published || app.Title != "旅行" || app.ID == "trip" {
		t.Fatal(app, err)
	}
	for _, p := range []string{"package.json", "src/main.js"} {
		if _, e := os.Stat(filepath.Join(app.ProjectPath, p)); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range []string{"project", "app", "dist"} {
		if _, e := os.Stat(filepath.Join(app.ProjectPath, p)); !os.IsNotExist(e) {
			t.Fatal("transport/build folder leaked", p, e)
		}
	}
	build, err := store.Build(t.Context(), app.ID, "")
	if err != nil || !slices.ContainsFunc(build.Files, func(file apps.File) bool { return file.Path == "assets/app.js" }) {
		t.Fatal(build, err)
	}
	collections, err := store.RecordCollections(t.Context(), app.ID)
	if err != nil || len(collections) != 0 {
		t.Fatal(collections, err)
	}
	assets, err := store.Assets(t.Context(), app.ID, 0)
	if err != nil || len(assets.Assets) != 0 {
		t.Fatal("package files became uploads", assets, err)
	}
	if _, err := store.WriteRecords(t.Context(), app.ID, []apps.RecordMutation{{
		ChangeID: "private-record", Operation: "put", Collection: "settings", ID: "private",
		Value: json.RawMessage(`{"private":true}`),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Install("trip", "en"); err != nil {
		t.Fatal(err)
	}
	if downloads.Load() != 1 || catalogCalls.Load() != 1 {
		t.Fatal(downloads.Load(), catalogCalls.Load())
	}
	record, err := store.GetRecord(t.Context(), app.ID, "settings", "private")
	if err != nil || string(record.Value) != `{"private":true}` {
		t.Fatal("repeat install replaced user records", record, err)
	}
	reopened, err := accountsettings.Open(filepath.Join(root, ".dsh", "account.json"), "alice", nil)
	if err != nil || reopened.Snapshot().Apps["trip"] != installed {
		t.Fatal("origin not durable", err)
	}
	if installed.CatalogURL != s.Remote.URL || installed.PackageID != entry.PackageID || installed.InstalledAt == "" {
		t.Fatal(installed)
	}
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, httptest.NewRequest("GET", Path+"/trip/assets/cover.png", nil))
	if response.Code != 200 || response.Body.String() != "cover" {
		t.Fatal(response.Code, response.Body)
	}
	// A second account receives an independent local instance and empty records.
	otherStore, otherAccount := stores(t, t.TempDir())
	other := New(t.Context(), otherStore, otherAccount, s.Remote.URL)
	defer other.Close()
	if err := other.Remote.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := other.Install("trip", "en"); err != nil {
		t.Fatal(err)
	}
	otherView := settled(t, other, "trip")
	otherID := otherView.Installations["trip"].AppID
	if otherID == app.ID || otherID == "" {
		t.Fatal(otherView)
	}
	otherCollections, err := otherStore.RecordCollections(t.Context(), otherID)
	if err != nil || len(otherCollections) != 0 {
		t.Fatal(otherCollections, err)
	}
}

func TestBadPackagesAndRetryLeaveNoPartialApp(t *testing.T) {
	for _, bad := range []map[string]string{
		{"project/src.js": "source", "app/no-index.html": "bad"},
		{"project/../../escape": "bad", "app/index.html": "bad"},
		{"project/src.js": "source", "app/index.html": "ok", "private/data.json": "bad"},
	} {
		t.Run(fmt.Sprint(len(bad), bad["app/no-index.html"]), func(t *testing.T) {
			store, account := stores(t, t.TempDir())
			archive := zipBytes(t, bad)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(archive) }))
			defer server.Close()
			s := New(t.Context(), store, account, server.URL)
			defer s.Close()
			s.Remote.entries = []Entry{{ID: "trip", Name: Text{"en": "Trip"}, PackageURL: server.URL, PackageID: "bad", Size: int64(len(archive))}}
			for range 2 {
				if err := s.Install("trip", "en"); err != nil {
					t.Fatal(err)
				}
				v := settled(t, s, "trip")
				if v.Operations["trip"].State != "failed" || len(v.Installations) != 0 {
					t.Fatal(v)
				}
				rows, err := store.List(t.Context())
				if err != nil || len(rows) != 0 {
					t.Fatal("partial App visible", rows, err)
				}
			}
		})
	}
}

func TestCatalogRefreshIsIndependentAndPreservesLastGoodSnapshot(t *testing.T) {
	var calls atomic.Int32
	var failed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if failed.Load() {
			http.Error(w, "offline", 503)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	m := NewRemote(server.URL)
	if _, err := m.Entries(); err == nil {
		t.Fatal("initial failure looks empty")
	}
	if err := m.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	failed.Store(true)
	if err := m.Refresh(t.Context()); err == nil {
		t.Fatal("expected failure")
	}
	for range 5 {
		entries, err := m.Entries()
		if err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("read fetched upstream", calls.Load())
	}
}

func TestHTTPOnlyInstallsCatalogIDsAndJobsOutliveRequests(t *testing.T) {
	store, account := stores(t, t.TempDir())
	s := New(t.Context(), store, account, "http://127.0.0.1/catalog")
	defer s.Close()
	s.Remote.entries = []Entry{}
	for _, input := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", Path + "/unknown/install", `{"language":"en"}`, 404},
		{"POST", Path + "/unknown/install", `{"url":"https://example.com/arbitrary.zip"}`, 400},
		{"DELETE", Path + "/trip/install", `{}`, 405},
		{"POST", Path + "/trip/update", `{}`, 404},
	} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(input.method, input.path, strings.NewReader(input.body)))
		if w.Code != input.want {
			t.Fatal(input, w.Code, w.Body)
		}
	}
	// The download is started from Service.ctx, not from the short POST request.
	started, release := make(chan struct{}), make(chan struct{})
	archive := zipBytes(t, map[string]string{"project/main.js": "source", "app/index.html": "<h1>Trip</h1>"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-release; _, _ = w.Write(archive) }))
	defer server.Close()
	s.Remote.entries = []Entry{{ID: "trip", Name: Text{"en": "Trip"}, PackageURL: server.URL, Size: int64(len(archive))}}
	ctx, cancel := context.WithCancel(t.Context())
	r := httptest.NewRequest("POST", Path+"/trip/install", strings.NewReader(`{}`)).WithContext(ctx)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	cancel()
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	<-started
	close(release)
	if settled(t, s, "trip").Installations["trip"].AppID == "" {
		t.Fatal("request cancellation stopped install")
	}
}

func TestDeleteClearsOriginByLocalUUIDAndAllowsFreshInstall(t *testing.T) {
	root := t.TempDir()
	store, account := stores(t, root)
	archive := zipBytes(t, map[string]string{"project/main.js": "source", "app/index.html": "<h1>Trip</h1>"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
	defer server.Close()
	s := New(t.Context(), store, account, server.URL)
	defer s.Close()
	s.Remote.entries = []Entry{{ID: "trip", Name: Text{"en": "Same title"}, PackageURL: server.URL, Size: int64(len(archive))}}
	if err := s.Install("trip", "en"); err != nil {
		t.Fatal(err)
	}
	original := settled(t, s, "trip").Installations["trip"]
	// Wait for the asynchronous operation to finish before deleting/reinstalling.
	s.wg.Wait()
	other, err := store.Create(t.Context(), "Same title", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := account.Update(t.Context(), func(d *accountsettings.Data) error {
		d.Apps["other"] = accountsettings.AppInstallation{AppID: other.ID}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		w := httptest.NewRecorder()
		store.Handler().ServeHTTP(w, httptest.NewRequest("DELETE", "/v1/apps/"+original.AppID, nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if _, ok := s.View().Installations["trip"]; ok {
		t.Fatal("market still installed")
	}
	reopened, err := accountsettings.Open(filepath.Join(root, ".dsh", "account.json"), "alice", nil)
	if err != nil || len(reopened.Snapshot().Apps) != 1 || reopened.Snapshot().Apps["other"].AppID != other.ID {
		t.Fatal("origins not scoped/durable", err)
	}
	if _, err := store.Get(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Install("trip", "en"); err != nil {
		t.Fatal(err)
	}
	fresh := settled(t, s, "trip").Installations["trip"]
	if fresh.AppID == original.AppID || fresh.AppID == "" {
		t.Fatal(fresh)
	}
	if collections, err := store.RecordCollections(t.Context(), fresh.AppID); err != nil || len(collections) != 0 {
		t.Fatal(collections, err)
	}
	// Ordinary, agent-created Apps go through the same public endpoint.
	if err := store.Delete(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.View().Installations["other"]; ok {
		t.Fatal("other origin remains")
	}
}

func TestStaleOriginIsNotInstalledAndDoesNotBlockReinstall(t *testing.T) {
	store, account := stores(t, t.TempDir())
	missing, _ := store.Create(t.Context(), "Missing", "")
	if err := store.Delete(t.Context(), missing.ID); err != nil {
		t.Fatal(err)
	}
	if err := account.Update(t.Context(), func(d *accountsettings.Data) error {
		d.Apps = map[string]accountsettings.AppInstallation{"trip": {AppID: missing.ID}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	archive := zipBytes(t, map[string]string{"project/main.js": "source", "app/index.html": "<h1>Trip</h1>"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
	defer server.Close()
	s := New(t.Context(), store, account, server.URL)
	defer s.Close()
	s.Remote.entries = []Entry{{ID: "trip", Name: Text{"en": "Trip"}, PackageURL: server.URL, Size: int64(len(archive))}}
	if len(s.View().Installations) != 0 {
		t.Fatal("stale origin exposed")
	}
	if err := s.Install("trip", "en"); err != nil {
		t.Fatal(err)
	}
	if got := settled(t, s, "trip").Installations["trip"].AppID; got == "" || got == missing.ID {
		t.Fatal(got)
	}
}

func TestDeleteRetriesWhenOriginPersistenceFails(t *testing.T) {
	root := t.TempDir()
	store, account := stores(t, root)
	ctx := t.Context()
	v, _ := store.Create(ctx, "Trip", "")
	if err := account.Update(ctx, func(d *accountsettings.Data) error {
		d.Apps = map[string]accountsettings.AppInstallation{"trip": {AppID: v.ID}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s := New(ctx, store, account, "http://localhost/catalog")
	defer s.Close()
	accountPath := filepath.Join(root, ".dsh", "account.json")
	if err := os.Rename(accountPath, accountPath+".backup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(accountPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, v.ID); err == nil {
		t.Fatal("failed origin write reported success")
	}
	if len(s.View().Installations) != 0 {
		t.Fatal("deleted App still appears installed")
	}
	if err := os.Remove(accountPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(accountPath+".backup", accountPath); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if len(account.Snapshot().Apps) != 0 {
		t.Fatal("retry did not clear stale origin")
	}
}

func TestUpdateReplacesTheApplicationAndKeepsUserRecords(t *testing.T) {
	store, account := stores(t, t.TempDir())
	pack := func(version string) []byte {
		return zipBytes(t, map[string]string{"project/main.js": version, "app/index.html": "<h1>" + version + "</h1>"})
	}
	var archive []byte
	entry := Entry{ID: "trip", Name: Text{"en": "Trip"}, Summary: Text{"en": "Your itinerary"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/catalog.json" {
			_ = json.NewEncoder(w).Encode([]Entry{entry})
			return
		}
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	entry.PackageURL, entry.SourceURL, entry.AssetBase = server.URL+"/trip.zip", server.URL+"/source", server.URL+"/"
	s := New(t.Context(), store, account, server.URL+"/catalog.json")
	defer s.Close()
	release := func(id string, content []byte) {
		t.Helper()
		archive, entry.PackageID, entry.Size = content, id, int64(len(content))
		if err := s.Remote.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(id string) View {
		t.Helper()
		for range 1000 {
			if v := s.View(); v.Operations["trip"].State == "failed" || v.Operations["trip"].State == "" && v.Installations["trip"].PackageID == id {
				return v
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("operation did not settle")
		return View{}
	}
	release("one", pack("first"))
	if err := s.Update("trip", "en"); err == nil {
		t.Fatal("updated an App that is not installed")
	}
	if err := s.Install("trip", "en"); err != nil {
		t.Fatal(err)
	}
	installed := finish("one").Installations["trip"]
	app, err := store.Get(t.Context(), installed.AppID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteRecords(t.Context(), app.ID, []apps.RecordMutation{{
		ChangeID: "private-record", Operation: "put", Collection: "settings", ID: "private",
		Value: json.RawMessage(`{"private":true}`),
	}}); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(app.ProjectPath, "main.js")
	if err := os.WriteFile(source, []byte("edited by the user"), 0o600); err != nil {
		t.Fatal(err)
	}
	check := func(wantSource, wantPage string) {
		t.Helper()
		raw, _ := os.ReadFile(source)
		page, err := store.Application(t.Context(), app.ID)
		record, recordErr := store.GetRecord(t.Context(), app.ID, "settings", "private")
		if string(raw) != wantSource || err != nil || !strings.Contains(page.HTML, wantPage) || recordErr != nil || string(record.Value) != `{"private":true}` {
			t.Fatalf("source=%q page=%q record=%s %v %v", raw, page.HTML, record.Value, err, recordErr)
		}
	}
	release("broken", zipBytes(t, map[string]string{"project/main.js": "x", "app/index.html": ""}))
	if err := s.Update("trip", "en"); err != nil {
		t.Fatal(err)
	}
	if v := finish("broken"); v.Operations["trip"].State != "failed" || v.Installations["trip"] != installed {
		t.Fatalf("failed update: %+v", v)
	}
	check("edited by the user", "first")
	release("two", pack("second"))
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, httptest.NewRequest("POST", Path+"/trip/update", strings.NewReader(`{"language":"en"}`)))
	if response.Code != 202 {
		t.Fatal(response.Code, response.Body)
	}
	if v := finish("two"); v.Installations["trip"].AppID != app.ID || v.Installations["trip"].PackageID != "two" {
		t.Fatalf("update: %+v", v)
	}
	check("second", "second")
	if raw, _ := os.ReadFile(filepath.Join(store.PreviousSource(app.ID), "main.js")); string(raw) != "edited by the user" {
		t.Fatalf("the user's edits were lost: %q", raw)
	}
}
