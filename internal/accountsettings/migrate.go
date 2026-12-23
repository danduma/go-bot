package accountsettings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"kami/internal/credentials"
	"kami/internal/durablefs"
	"kami/internal/localstate"
	"kami/internal/modelsettings"
	"kami/internal/providersettings"
	"kami/plugin"
	imageproviders "kami/providers/image"
	webproviders "kami/providers/web"
)

// LegacyFields is the complete, explicit cleanup/rollback boundary. Never
// restore a whole user hash: transport identity and client leases may change.
var LegacyFields = []string{"mainSessionId", "llm", "sessionModels", "modelRevision", "webSearch", "imageGeneration", "plugins", "proactive"}

type MigrationResult struct {
	UserID      string `json:"userId"`
	Status      string `json:"status"`
	Endpoints   int    `json:"endpoints"`
	Sessions    int    `json:"sessions"`
	Credentials int    `json:"credentials"`
	Backup      string `json:"backup,omitempty"`
}

type migrationPlan struct {
	data    Data
	records map[string]credentials.Record
}

func convertLegacy(home, userID string, fields map[string]string) (migrationPlan, error) {
	p := migrationPlan{data: New(userID, plugin.Settings{}), records: map[string]credentials.Record{}}
	p.data.MainSessionID = fields["mainSessionId"]
	if uuid.Validate(p.data.MainSessionID) != nil {
		return p, errors.New("legacy main Session identity is missing or invalid")
	}
	decode := func(field string, out any) error {
		value, ok := fields[field]
		if !ok {
			return nil
		}
		if json.Unmarshal([]byte(value), out) != nil {
			return fmt.Errorf("invalid legacy %s", field)
		}
		return nil
	}
	var catalog modelsettings.Catalog
	if err := decode("llm", &catalog); err != nil {
		return p, err
	}
	p.data.Models.DefaultEndpointID = catalog.DefaultEndpointID
	addSecret := func(key, value string) (string, error) {
		if value == "" {
			return "", nil
		}
		if !credentials.ValidKey(key) {
			return "", errors.New("invalid legacy credential identity")
		}
		record := credentials.Record{Kind: "api-key", Key: &value}
		if record.Validate() != nil {
			return "", errors.New("invalid legacy credential")
		}
		p.records[key] = record
		return key, nil
	}
	for id, e := range catalog.Endpoints {
		if uuid.Validate(id) != nil || !modelsettings.ValidProtocol(e.Protocol) {
			return p, errors.New("invalid legacy endpoint identity or protocol")
		}
		key, err := addSecret("model/endpoint-"+id, e.APIKey)
		if err != nil {
			return p, err
		}
		p.data.Models.Endpoints[id] = Endpoint{Protocol: e.Protocol, Name: e.Name, BaseURL: e.BaseURL, Models: e.Models, CredentialKey: key}
	}
	// Preserve Host reservations, then overlay explicit Redis selections, exactly
	// matching the previous runtime's precedence.
	dir := filepath.Join(home, "storages", "scheduled-models")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return p, err
	}
	for _, file := range entries {
		id, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok || uuid.Validate(id) != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			return p, err
		}
		var choice modelsettings.Selection
		if json.Unmarshal(b, &choice) != nil {
			return p, errors.New("invalid scheduled model reservation")
		}
		p.data.SessionModels[id] = choice
	}
	var explicit map[string]modelsettings.Selection
	if err := decode("sessionModels", &explicit); err != nil {
		return p, err
	}
	for id, choice := range explicit {
		if uuid.Validate(id) != nil {
			return p, errors.New("invalid legacy Session model identity")
		}
		p.data.SessionModels[id] = choice
	}
	for _, item := range []struct {
		field, namespace, defaultID string
		target                      *Provider
	}{
		{"webSearch", "web-search", webproviders.Default, &p.data.WebSearch},
		{"imageGeneration", "image-generation", imageproviders.Default, &p.data.ImageGeneration},
	} {
		var old providersettings.Settings
		if err := decode(item.field, &old); err != nil {
			return p, err
		}
		next := Provider{Provider: old.Provider, Entries: map[string]ProviderEntry{}}
		if old.APIKey != "" {
			if old.Entries == nil {
				old.Entries = map[string]providersettings.Credential{}
			}
			old.Entries[item.defaultID] = old.Entry(item.defaultID, item.defaultID)
		}
		for id, e := range old.Entries {
			key, err := addSecret(item.namespace+"/provider-"+id, e.APIKey)
			if err != nil {
				return p, err
			}
			next.Entries[id] = ProviderEntry{Model: e.Model, CredentialKey: key}
		}
		*item.target = next
	}
	if err := decode("plugins", &p.data.Plugins); err != nil {
		return p, err
	}
	if err := p.data.Plugins.Validate(); err != nil {
		return p, errors.New("invalid legacy plugin settings")
	}
	if err := decode("proactive", &p.data.Proactive); err != nil {
		return p, err
	}
	p.data = clone(p.data)
	return p, nil
}

// Migrate executes on the mounted account volume, with the old Controller and
// Host stopped. It never connects to Redis; the maintenance caller cleans Redis
// only after this function verifies both files by reopening them from disk.
func Migrate(ctx context.Context, home, userID string, fields map[string]string, apply bool) (MigrationResult, error) {
	result := MigrationResult{UserID: userID, Status: "checked"}
	if !filepath.IsAbs(home) {
		return result, errors.New("migration requires an absolute persistent account directory")
	}
	info, err := os.Stat(filepath.Dir(home))
	if err != nil || !info.IsDir() {
		return result, errors.New("persistent account directory is unavailable")
	}
	secretPath := filepath.Join(home, credentials.Filename)
	secrets, err := credentials.Open(secretPath, credentials.Options{})
	if err != nil {
		return result, err
	}
	defer secrets.Close()
	path := filepath.Join(home, "storages", Filename)
	if len(fields) == 0 {
		if _, err := Open(path, userID, secrets); err != nil {
			return result, errors.New("no legacy settings and no valid Host account settings")
		}
		result.Status = "already-migrated"
		return result, nil
	}
	p, err := convertLegacy(home, userID, fields)
	if err != nil {
		return result, err
	}
	result.Endpoints = len(p.data.Models.Endpoints)
	result.Sessions = len(p.data.SessionModels)
	result.Credentials = len(p.records)
	// Check conflicts before writing backups or any configuration.
	for key, expected := range p.records {
		actual, err := secrets.ReadRecord(key)
		if err != nil {
			return result, err
		}
		if actual != nil && !reflect.DeepEqual(*actual, expected) {
			return result, fmt.Errorf("credential conflict at %s", key)
		}
	}
	existing, err := Open(path, userID, secrets)
	if err == nil {
		if !reflect.DeepEqual(existing.Snapshot(), p.data) {
			return result, errors.New("Host settings differ from legacy settings; refusing overwrite")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	if !apply {
		return result, nil
	}
	backup := filepath.Join(home, "development-backups", "account-settings-"+time.Now().UTC().Format("20060102T150405.000000000Z"))
	if err := durablefs.EnsureDirectory(backup); err != nil {
		return result, err
	}
	b, _ := json.Marshal(fields)
	if err := localstate.WritePrivate(filepath.Join(backup, "redis-fields.json"), b); err != nil {
		return result, err
	}
	for _, rel := range []string{credentials.Filename, filepath.Join("storages", Filename)} {
		b, err := os.ReadFile(filepath.Join(home, rel))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return result, err
		}
		if err := durablefs.EnsureDirectory(filepath.Dir(filepath.Join(backup, rel))); err != nil {
			return result, err
		}
		if err := localstate.WritePrivate(filepath.Join(backup, rel), b); err != nil {
			return result, err
		}
	}
	legacyDir := filepath.Join(home, "storages", "scheduled-models")
	if entries, e := os.ReadDir(legacyDir); e == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			b, err := os.ReadFile(filepath.Join(legacyDir, entry.Name()))
			if err != nil {
				return result, err
			}
			dest := filepath.Join(backup, "scheduled-models", entry.Name())
			if err := durablefs.EnsureDirectory(filepath.Dir(dest)); err != nil {
				return result, err
			}
			if err := localstate.WritePrivate(dest, b); err != nil {
				return result, err
			}
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return result, e
	}
	// Record what did not exist, so rollback can remove newly created files.
	manifest := map[string]bool{}
	for _, rel := range []string{credentials.Filename, filepath.Join("storages", Filename)} {
		_, err := os.Stat(filepath.Join(home, rel))
		manifest[rel] = err == nil
	}
	b, _ = json.Marshal(manifest)
	if err := localstate.WritePrivate(filepath.Join(backup, "files-existed.json"), b); err != nil {
		return result, err
	}
	if err := secrets.UpdateRecords(ctx, func(records map[string]credentials.Record) error {
		for key, value := range p.records {
			if old, ok := records[key]; ok && !reflect.DeepEqual(old, value) {
				return fmt.Errorf("credential conflict at %s", key)
			}
			records[key] = value
		}
		return nil
	}); err != nil {
		return result, err
	}
	if existing == nil {
		if _, err := Create(path, p.data, secrets); err != nil {
			return result, err
		}
	}
	// Reopen rather than trusting either in-memory snapshot.
	verifySecrets, err := credentials.Open(secretPath, credentials.Options{})
	if err != nil {
		return result, err
	}
	defer verifySecrets.Close()
	verify, err := Open(path, userID, verifySecrets)
	if err != nil {
		return result, err
	}
	if !reflect.DeepEqual(verify.Snapshot(), p.data) {
		return result, errors.New("persisted account settings verification failed")
	}
	for key, expected := range p.records {
		actual, err := verifySecrets.ReadRecord(key)
		if err != nil || actual == nil || !reflect.DeepEqual(*actual, expected) {
			return result, fmt.Errorf("persisted credential verification failed at %s", key)
		}
	}
	result.Status = "verified"
	result.Backup = backup
	return result, nil
}
