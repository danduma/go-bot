package accountsettings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"kami/internal/credentials"
	"kami/internal/localstate"
	"kami/internal/modelsettings"
)

func legacyFixture(t *testing.T) (string, map[string]string, string, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), ".dsh")
	if err := os.MkdirAll(filepath.Join(home, "storages", "scheduled-models"), 0700); err != nil {
		t.Fatal(err)
	}
	id, main := uuid.NewString(), uuid.NewString()
	fields := map[string]string{"mainSessionId": main, "modelRevision": "9", "plugins": `{"packages":{}}`, "proactive": `{"enabled":true}`, "webSearch": `{"apiKey":"legacy-search","entries":{"deepseek":{"apiKey":""},"brave":{"apiKey":"brave-secret"}}}`, "imageGeneration": `{"provider":"seedream","entries":{"seedream":{"apiKey":"image-secret","model":"image-model"}}}`}
	b, _ := json.Marshal(modelsettings.Catalog{DefaultEndpointID: id, Endpoints: map[string]modelsettings.Endpoint{id: {Protocol: "responses", Name: "Old", BaseURL: "https://models.example/v1", APIKey: "model-secret", Models: []string{"second", "first"}}}})
	fields["llm"] = string(b)
	b, _ = json.Marshal(map[string]modelsettings.Selection{main: {EndpointID: id, ModelID: "first"}})
	fields["sessionModels"] = string(b)
	b, _ = json.Marshal(modelsettings.Selection{EndpointID: id, ModelID: "second"})
	if err := localstate.WritePrivate(filepath.Join(home, "storages", "scheduled-models", main+".json"), b); err != nil {
		t.Fatal(err)
	}
	return home, fields, id, main
}
func TestMigrationPreservesCredentialsSelectionsAndRetries(t *testing.T) {
	home, fields, id, main := legacyFixture(t)
	secrets, err := credentials.Open(filepath.Join(home, credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.Set(t.Context(), "PLUGIN_REF", "existing-ref-secret"); err != nil {
		t.Fatal(err)
	}
	pluginKey := "existing-plugin-secret"
	_, err = secrets.ModifyRecord(t.Context(), "plugin/existing", func(*credentials.Record) (*credentials.Record, error) {
		return &credentials.Record{Kind: "api-key", Key: &pluginKey}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Close()
	result, err := Migrate(t.Context(), home, "alice", fields, false)
	if err != nil || result.Status != "checked" {
		t.Fatal("dry run", err)
	}
	if _, err := os.Stat(filepath.Join(home, "storages", Filename)); !os.IsNotExist(err) {
		t.Fatal("dry run changed files")
	}
	// Simulate interruption after credentials committed but before JSON commit.
	plan, err := convertLegacy(home, "alice", fields)
	if err != nil {
		t.Fatal(err)
	}
	secrets, err = credentials.Open(filepath.Join(home, credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.UpdateRecords(t.Context(), func(records map[string]credentials.Record) error {
		for k, v := range plan.records {
			records[k] = v
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_ = secrets.Close()
	result, err = Migrate(t.Context(), home, "alice", fields, true)
	if err != nil || result.Status != "verified" {
		t.Fatal("apply", err)
	}
	if _, err := os.Stat(filepath.Join(result.Backup, "redis-fields.json")); err != nil {
		t.Fatal("missing private backup")
	}
	secrets, err = credentials.Open(filepath.Join(home, credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer secrets.Close()
	s, err := Open(filepath.Join(home, "storages", Filename), "alice", secrets)
	if err != nil {
		t.Fatal(err)
	}
	state := s.ModelSnapshot()
	if state.Sessions[main].ModelID != "first" || state.Catalog.Default().ModelID != "second" || s.Snapshot().MainSessionID != main {
		t.Fatal("migration changed main ID, order or precedence")
	}
	if state.Catalog.Endpoints[id].APIKey != "model-secret" || s.ProviderSettings(false).Entries["deepseek"].APIKey != "" || s.ProviderSettings(false).Entries["brave"].APIKey != "brave-secret" {
		t.Fatal("credential conversion resurrected cleared key or lost key")
	}
	if record, err := secrets.ReadRecord("plugin/existing"); err != nil || record == nil || *record.Key != pluginKey {
		t.Fatal("plugin credential lost")
	}
	b, _ := os.ReadFile(filepath.Join(home, credentials.Filename))
	if !strings.Contains(string(b), "existing-ref-secret") {
		t.Fatal("plugin ref lost")
	}
	b, _ = os.ReadFile(s.path)
	if strings.Contains(string(b), "-secret") {
		t.Fatal("secret in account JSON")
	}
	// JSON committed, Redis cleanup/response lost: repeat verifies without overwrite.
	if _, err := Migrate(t.Context(), home, "alice", fields, true); err != nil {
		t.Fatal("retry", err)
	}
	if result, err := Migrate(t.Context(), home, "alice", map[string]string{}, true); err != nil || result.Status != "already-migrated" {
		t.Fatal("completed retry", err)
	}
	if err := s.Update(t.Context(), func(d *Data) error { d.Proactive.Enabled = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(t.Context(), home, "alice", fields, true); err == nil {
		t.Fatal("legacy retry overwrote newer Host settings")
	}
}
func TestMigrationRejectsCredentialConflictBeforeWritingJSON(t *testing.T) {
	home, fields, id, _ := legacyFixture(t)
	secrets, err := credentials.Open(filepath.Join(home, credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	value := "other-secret"
	_, err = secrets.ModifyRecord(t.Context(), "model/endpoint-"+id, func(*credentials.Record) (*credentials.Record, error) {
		return &credentials.Record{Kind: "api-key", Key: &value}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = secrets.Close()
	if _, err := Migrate(t.Context(), home, "alice", fields, true); err == nil || strings.Contains(err.Error(), value) {
		t.Fatal("conflict must stop safely")
	}
	if _, err := os.Stat(filepath.Join(home, "storages", Filename)); !os.IsNotExist(err) {
		t.Fatal("conflict wrote config")
	}
}
