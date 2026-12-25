package accountsettings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"kami/internal/credentials"
	"kami/internal/modelsettings"
	"kami/plugin"
)

func testStore(t *testing.T) (*Store, *credentials.Store) {
	t.Helper()
	home := t.TempDir()
	secrets, err := credentials.Open(filepath.Join(home, credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.Close() })
	s, err := Create(filepath.Join(home, "storages", Filename), New("alice", plugin.Settings{}), secrets)
	if err != nil {
		t.Fatal(err)
	}
	return s, secrets
}
func callSettings(t *testing.T, s *Store, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	if strings.Contains(path, "models") {
		s.ModelsHTTP(w, r)
	} else {
		s.ProviderHTTP(w, r, strings.Contains(path, "image-generation"))
	}
	return w
}
func addEndpoint(t *testing.T, s *Store) string {
	t.Helper()
	w := callSettings(t, s, "POST", settingsPath+"/endpoints", `{"name":"Fixture","protocol":"anthropic_messages","baseUrl":"https://models.example/v1","apiKey":"old-fixture-secret","models":["first","second"]}`)
	if w.Code != 201 {
		t.Fatalf("endpoint create failed: %d", w.Code)
	}
	var output struct{ EndpointID string }
	if json.Unmarshal(w.Body.Bytes(), &output) != nil {
		t.Fatal("invalid create response")
	}
	return output.EndpointID
}
func TestSecretsStayOutOfJSONAndPublicViewsAcrossRestart(t *testing.T) {
	s, secrets := testStore(t)
	id := addEndpoint(t, s)
	for _, test := range []struct{ path, body string }{
		{"/v1/settings/web-search", `{"provider":"brave","apiKey":"search-fixture-secret"}`},
		{"/v1/settings/image-generation", `{"provider":"seedream","model":"image-fixture","apiKey":"image-fixture-secret"}`},
	} {
		w := callSettings(t, s, "PUT", test.path, test.body)
		if w.Code != 200 || strings.Contains(w.Body.String(), "fixture-secret") {
			t.Fatalf("provider update: %d", w.Code)
		}
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "fixture-secret") || strings.Contains(string(b), `"apiKey"`) {
		t.Fatal("secret leaked into account JSON")
	}
	for _, path := range []string{settingsPath, "/v1/settings/web-search", "/v1/settings/image-generation"} {
		w := callSettings(t, s, "GET", path, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), "fixture-secret") || !strings.Contains(w.Body.String(), `"hasApiKey":true`) {
			t.Fatal("unsafe or missing public credential projection")
		}
	}
	// An agent of the owner can do this, and it must not lock the owner out.
	if err := os.Chmod(s.path, 0o666); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.path, "alice", secrets)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.ModelSnapshot().Catalog.Endpoints[id].APIKey != "old-fixture-secret" || reopened.ProviderSettings(false).Entries["brave"].APIKey != "search-fixture-secret" || reopened.ProviderSettings(true).Entries["seedream"].APIKey != "image-fixture-secret" {
		t.Fatal("restart lost credentials")
	}
	if _, err := Open(s.path, "bob", secrets); err == nil {
		t.Fatal("cross-account document accepted")
	}
	if info, _ := os.Stat(s.path); info.Mode().Perm() != 0600 {
		t.Fatal("settings permissions")
	}
}
func TestCredentialReferenceSwitchSurvivesFailedJSONWrite(t *testing.T) {
	s, secrets := testStore(t)
	id := addEndpoint(t, s)
	old := s.Snapshot().Models.Endpoints[id]
	var notified int
	unsubscribe := s.Subscribe(func() { notified++ })
	defer unsubscribe()
	validPath := s.path
	s.path = filepath.Join(filepath.Dir(s.path), "missing-directory", Filename)
	err := s.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		e := state.Catalog.Endpoints[id]
		e.BaseURL = "https://new.example/v1"
		e.APIKey = "new-fixture-secret"
		state.Catalog.Endpoints[id] = e
		return nil
	})
	if err == nil || notified != 0 {
		t.Fatal("failed commit was published")
	}
	if s.Snapshot().Models.Endpoints[id].CredentialKey != old.CredentialKey || s.ModelSnapshot().Catalog.Endpoints[id].APIKey != "old-fixture-secret" || s.ModelSnapshot().Catalog.Endpoints[id].BaseURL != old.BaseURL {
		t.Fatal("failed reference switch changed active endpoint")
	}
	s.path = validPath
	if err := s.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		e := state.Catalog.Endpoints[id]
		e.APIKey = "new-fixture-secret"
		state.Catalog.Endpoints[id] = e
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if notified != 1 || s.ModelSnapshot().Catalog.Endpoints[id].APIKey != "new-fixture-secret" {
		t.Fatal("successful reference switch not applied")
	}
	if record, err := secrets.ReadRecord(old.CredentialKey); err != nil || record != nil {
		t.Fatal("obsolete dedicated credential not removed")
	}
	if err := s.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error { delete(state.Catalog.Endpoints, id); return nil }); err != nil {
		t.Fatal(err)
	}
}
func TestConcurrentSelectionsAreMergedAndSnapshotsAreIsolated(t *testing.T) {
	s, _ := testStore(t)
	endpoint := addEndpoint(t, s)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Go(func() {
			sid := uuid.NewString()
			if err := s.ChangeModels(context.Background(), func(state *modelsettings.Snapshot) error {
				state.Sessions[sid] = modelsettings.Selection{EndpointID: endpoint, ModelID: "first"}
				return nil
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(s.Snapshot().SessionModels) != 20 {
		t.Fatal("concurrent updates were lost")
	}
	snapshot := s.Snapshot()
	delete(snapshot.Models.Endpoints, endpoint)
	if len(s.Snapshot().Models.Endpoints) != 1 {
		t.Fatal("snapshot mutated store")
	}
	if err := s.Update(t.Context(), func(d *Data) error { d.MainSessionID = uuid.NewString(); return nil }); err == nil {
		t.Fatal("identity changed")
	}
	if err := s.Update(t.Context(), func(*Data) error { return errors.New("abort") }); err == nil {
		t.Fatal("aborted update succeeded")
	}
}
func TestModelValidationAndOriginChangeRequireExplicitKey(t *testing.T) {
	s, _ := testStore(t)
	id := addEndpoint(t, s)
	for _, body := range []string{`{"protocol":"guess"}`, `{"baseUrl":"https://models.example/v1/messages"}`, `{"baseUrl":"https://elsewhere.example/v1"}`, `{"credentialKey":"plugin/private"}`} {
		if w := callSettings(t, s, "PATCH", settingsPath+"/endpoints/"+id, body); w.Code != 400 {
			t.Fatalf("invalid patch accepted: %d", w.Code)
		}
	}
	if e := s.ModelSnapshot().Catalog.Endpoints[id]; e.Protocol != modelsettings.AnthropicMessages || e.BaseURL != "https://models.example/v1" {
		t.Fatal("invalid patch changed endpoint")
	}
	if w := callSettings(t, s, "PATCH", settingsPath+"/endpoints/"+id, `{"baseUrl":"https://new.example/v1","apiKey":"replacement"}`); w.Code != 200 {
		t.Fatal("explicit origin/key switch failed")
	}
}

func TestProviderSaveActivationRemovalAndKeyOptionalSelection(t *testing.T) {
	s, secrets := testStore(t)
	path := "/v1/settings/web-search"
	for _, id := range []string{"brave", "tavily", "zhipu"} {
		w := callSettings(t, s, "PUT", path, `{"provider":"`+id+`","apiKey":"`+id+`-fixture-secret","activate":false}`)
		if w.Code != 200 || s.ProviderSettings(false).Provider != "" {
			t.Fatal("saving an inactive provider changed selection")
		}
	}
	for _, id := range []string{"brave", "tavily", "zhipu"} {
		if w := callSettings(t, s, "PUT", path, `{"provider":"`+id+`","activate":true}`); w.Code != 200 {
			t.Fatal("saved provider could not activate")
		}
		reopened, err := Open(s.path, "alice", secrets)
		if err != nil || reopened.ProviderSettings(false).Provider != id || reopened.ProviderSettings(false).Entries[id].APIKey != id+"-fixture-secret" {
			t.Fatal("activation or secret did not survive restart")
		}
	}
	if w := callSettings(t, s, "PUT", path, `{"provider":"doubao","activate":true}`); w.Code != 400 {
		t.Fatal("keyed provider activated without a key")
	}
	if w := callSettings(t, s, "PUT", path, `{"provider":"keenable","activate":true}`); w.Code != 200 {
		t.Fatal("key-optional provider required a key")
	}
	if w := callSettings(t, s, "DELETE", path+"?provider=zhipu", ""); w.Code != 200 || s.ProviderSettings(false).Entries["zhipu"].APIKey != "" || s.ProviderSettings(false).Entries["brave"].APIKey == "" {
		t.Fatal("removing one key affected another provider")
	}
}

func TestCommittedReferenceSurvivesCredentialCleanupFailure(t *testing.T) {
	s, secrets := testStore(t)
	id := addEndpoint(t, s)
	oldKey := s.Snapshot().Models.Endpoints[id].CredentialKey
	// Interrupt the credential service after preparing the new record. The
	// account commit must still succeed even though obsolete-record cleanup fails.
	unsubscribe := secrets.Subscribe(func(credentials.Update) { _ = secrets.Close() })
	defer unsubscribe()
	if err := s.ChangeModels(t.Context(), func(state *modelsettings.Snapshot) error {
		e := state.Catalog.Endpoints[id]
		e.APIKey = "replacement-fixture-secret"
		state.Catalog.Endpoints[id] = e
		return nil
	}); err != nil {
		t.Fatal("cleanup failure undid the reference commit", err)
	}
	reopenedSecrets, err := credentials.Open(filepath.Join(filepath.Dir(filepath.Dir(s.path)), credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer reopenedSecrets.Close()
	reopened, err := Open(s.path, "alice", reopenedSecrets)
	if err != nil || reopened.ModelSnapshot().Catalog.Endpoints[id].APIKey != "replacement-fixture-secret" || reopened.Snapshot().Models.Endpoints[id].CredentialKey == oldKey {
		t.Fatal("committed reference was lost after cleanup failed")
	}
}
