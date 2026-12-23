package host

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sessionformat "kami/harness/session"
	"kami/internal/accountsettings"
	"kami/internal/credentials"
	"kami/internal/hostruntime"
	"kami/internal/modelsettings"
	"kami/plugin"
)

func hostTestAccount(t *testing.T) (*accountsettings.Store, *credentials.Store) {
	t.Helper()
	home := t.TempDir()
	secrets, err := credentials.Open(filepath.Join(home, credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.Close() })
	s, err := accountsettings.Create(filepath.Join(home, "storages", accountsettings.Filename), accountsettings.New("alice", plugin.Settings{}), secrets)
	if err != nil {
		t.Fatal(err)
	}
	return s, secrets
}

func TestMainSessionModelChecksBelongToHost(t *testing.T) {
	s, _ := hostTestAccount(t)
	main := s.Snapshot().MainSessionID
	m := &hostModels{account: s}
	m.refresh()
	unsubscribe := s.Subscribe(func() { m.refresh() })
	defer unsubscribe()
	accepted := 0
	native := &hostruntime.NativeHost{ReadSessionHeader: func(_ context.Context, id string) (sessionformat.Header, error) {
		if id != main {
			return sessionformat.Header{}, os.ErrNotExist
		}
		return sessionformat.Header{}, nil
	}, Archived: func(string) (bool, error) { return false, nil }}
	h := &hostAccountHTTP{store: s, native: native, models: m, base: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { accepted++; w.WriteHeader(202) })}
	call := func(id string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/sessions/"+id+"/messages", strings.NewReader(`{"content":"hello"}`)))
		if w.Code != want {
			t.Fatalf("message status %d, want %d", w.Code, want)
		}
	}
	call(main, 409)
	call("00000000-0000-4000-8000-000000000001", 404)
	if err := s.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		state.Catalog = modelsettings.Catalog{DefaultEndpointID: "test", Endpoints: map[string]modelsettings.Endpoint{"test": {Name: "Fixture", BaseURL: "https://example.com/v1", APIKey: "fixture", Models: []string{"first", "second"}}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	call(main, 202)
	if s.ModelSnapshot().Sessions[main].ModelID != "first" {
		t.Fatal("main selection was not persisted")
	}
	if err := s.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		e := state.Catalog.Endpoints["test"]
		e.Models = []string{"second"}
		state.Catalog.Endpoints["test"] = e
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	call(main, 409)
	if accepted != 1 {
		t.Fatal("invalid model was allowed or silently switched")
	}
}

func TestNewAccountInitializationAndExistingVolumeGuard(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".dsh")
	secrets, err := credentials.Open(filepath.Join(home, credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer secrets.Close()
	s, created, err := openAccountSettings(t.Context(), home, "alice", secrets)
	if err != nil {
		t.Fatal(err)
	}
	if !created || len(s.Snapshot().Plugins.Packages) != 0 {
		t.Fatal("New account recorded plugins before installation")
	}
	main := s.Snapshot().MainSessionID
	if err := s.Update(t.Context(), func(d *accountsettings.Data) error { d.Plugins = plugin.Settings{}.Clone(); return nil }); err != nil {
		t.Fatal(err)
	}
	reopened, created, err := openAccountSettings(t.Context(), home, "alice", secrets)
	if err != nil || created || reopened.Snapshot().MainSessionID != main || len(reopened.Snapshot().Plugins.Packages) != 0 {
		t.Fatal("restart replaced main identity or restored removed defaults")
	}
	if err := os.Remove(filepath.Join(home, "storages", accountsettings.Filename)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "sessions", "existing.jsonl"), []byte("existing history"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openAccountSettings(t.Context(), home, "alice", secrets); err == nil {
		t.Fatal("existing volume was silently reinitialized")
	}
}
