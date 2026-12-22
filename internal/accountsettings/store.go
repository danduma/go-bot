// Package accountsettings owns the Host's durable user configuration.
// Secrets belong to credentials.Store; this document contains references only.
package accountsettings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/google/uuid"
	"go-bot/internal/credentials"
	"go-bot/internal/durablefs"
	"go-bot/internal/localstate"
	"go-bot/internal/modelsettings"
	proactive "go-bot/internal/proactivesettings"
	"go-bot/plugin"
)

const Filename = "account.json"

type Profile struct {
	UserID string `json:"userId"`
}
type Endpoint struct {
	AuthType                    string   `json:"authType,omitempty"`
	Provider                    string   `json:"provider,omitempty"`
	PlanUsageNoticeAcknowledged bool     `json:"planUsageNoticeAcknowledged,omitempty"`
	Protocol                    string   `json:"protocol"`
	Name                        string   `json:"name"`
	BaseURL                     string   `json:"baseUrl"`
	Models                      []string `json:"models"`
	CredentialKey               string   `json:"credentialKey,omitempty"`
	ReasoningEffort             string   `json:"reasoningEffort,omitempty"`
}
type Models struct {
	OAuthHostID       string              `json:"oauthHostId,omitempty"`
	DefaultEndpointID string              `json:"defaultEndpointId"`
	Endpoints         map[string]Endpoint `json:"endpoints"`
}
type ProviderEntry struct {
	Model         string `json:"model,omitempty"`
	CredentialKey string `json:"credentialKey,omitempty"`
}
type Provider struct {
	Provider string                   `json:"provider,omitempty"`
	Entries  map[string]ProviderEntry `json:"entries,omitempty"`
}
type Data struct {
	Profile         Profile                            `json:"profile"`
	MainSessionID   string                             `json:"mainSessionId"`
	Models          Models                             `json:"models"`
	SessionModels   map[string]modelsettings.Selection `json:"sessionModels"`
	WebSearch       Provider                           `json:"webSearch"`
	ImageGeneration Provider                           `json:"imageGeneration"`
	Plugins         plugin.Settings                    `json:"plugins"`
	Spaces          map[string]SpaceInstallation       `json:"spaces,omitempty"`
	Proactive       proactive.Settings                 `json:"proactive"`
}

// SpaceInstallation links a public application to an account's ordinary Space.
// It describes the imported package, not a managed runtime version.
type SpaceInstallation struct {
	SpaceID     string `json:"spaceId"`
	CatalogURL  string `json:"catalogUrl"`
	PackageID   string `json:"packageId"`
	PackageURL  string `json:"packageUrl"`
	InstalledAt string `json:"installedAt"`
}

func New(userID string, plugins plugin.Settings) Data {
	return Data{Profile: Profile{UserID: userID}, MainSessionID: uuid.NewString(),
		Models: Models{Endpoints: map[string]Endpoint{}}, SessionModels: map[string]modelsettings.Selection{}, Plugins: plugins.Clone()}
}

type Store struct {
	path        string
	credentials *credentials.Store
	writeMu     sync.Mutex
	mu          sync.RWMutex
	data        Data
	observers   map[uint64]func()
	next        uint64
}

// Open never initializes a missing file. The caller must distinguish a new
// account from an old data volume requiring migration or backup recovery.
func Open(path, userID string, secrets *credentials.Store) (*Store, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("account settings must be a private regular file")
	}
	var d Data
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&d) != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return nil, errors.New("invalid account settings")
	}
	if d.Profile.UserID != userID || uuid.Validate(d.MainSessionID) != nil {
		return nil, errors.New("account settings identity mismatch")
	}
	return &Store{path: path, credentials: secrets, data: d, observers: map[uint64]func(){}}, nil
}

// Create publishes a new account after its initializer has checked the volume.
func Create(path string, d Data, secrets *credentials.Store) (*Store, error) {
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("account settings already exist or are inaccessible")
	}
	if err := durablefs.EnsureDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := localstate.WritePrivate(path, append(b, '\n')); err != nil {
		return nil, err
	}
	return Open(path, d.Profile.UserID, secrets)
}

func clone(d Data) Data {
	b, _ := json.Marshal(d)
	var out Data
	_ = json.Unmarshal(b, &out)
	return out
}
func (s *Store) Snapshot() Data { s.mu.RLock(); defer s.mu.RUnlock(); return clone(s.data) }

func (s *Store) Subscribe(fn func()) func() {
	s.mu.Lock()
	s.next++
	id := s.next
	s.observers[id] = fn
	s.mu.Unlock()
	return func() { s.mu.Lock(); delete(s.observers, id); s.mu.Unlock() }
}

func (s *Store) Update(ctx context.Context, fn func(*Data) error) error {
	return s.mutate(ctx, func(d *Data) ([]string, error) { return nil, fn(d) })
}

// mutate serializes secret preparation and reference commits. A failed JSON
// write leaves the previous snapshot and its credential references active.
func (s *Store) mutate(ctx context.Context, fn func(*Data) ([]string, error)) error {
	s.writeMu.Lock()
	before := s.Snapshot()
	next := clone(before)
	obsolete, err := fn(&next)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && (next.Profile != before.Profile || next.MainSessionID != before.MainSessionID) {
		err = errors.New("account identity is immutable")
	}
	if err == nil && reflect.DeepEqual(next, before) {
		s.writeMu.Unlock()
		return nil
	}
	if err == nil {
		var b []byte
		b, err = json.MarshalIndent(next, "", "  ")
		if err == nil {
			err = localstate.WritePrivate(s.path, append(b, '\n'))
		}
	}
	var observers []func()
	if err == nil {
		s.mu.Lock()
		s.data = next
		for _, fn := range s.observers {
			observers = append(observers, fn)
		}
		s.mu.Unlock()
		// Cleanup failure cannot undo a committed reference switch. Orphaned
		// dedicated records are harmless and remain available for explicit cleanup.
		for _, key := range obsolete {
			if key != "" && !references(next, key) {
				_ = s.credentials.DeleteRecord(context.WithoutCancel(ctx), key)
			}
		}
	}
	s.writeMu.Unlock()
	if err == nil {
		for _, fn := range observers {
			fn()
		}
	}
	return err
}

func references(d Data, key string) bool {
	for _, e := range d.Models.Endpoints {
		if e.CredentialKey == key {
			return true
		}
	}
	for _, p := range []Provider{d.WebSearch, d.ImageGeneration} {
		for _, e := range p.Entries {
			if e.CredentialKey == key {
				return true
			}
		}
	}
	return false
}

func (s *Store) secret(key string) string {
	if key == "" || s.credentials == nil {
		return ""
	}
	r, err := s.credentials.ReadRecord(key)
	if err != nil || r == nil || r.Kind != "api-key" || r.Key == nil {
		return ""
	}
	return *r.Key
}
func (s *Store) newSecret(ctx context.Context, namespace, value string) (string, error) {
	if value == "" {
		return "", nil
	}
	key := namespace + "/key-" + uuid.NewString()
	_, err := s.credentials.ModifyRecord(ctx, key, func(*credentials.Record) (*credentials.Record, error) {
		return &credentials.Record{Kind: "api-key", Key: &value}, nil
	})
	return key, err
}
