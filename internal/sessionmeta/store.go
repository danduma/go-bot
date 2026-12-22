// Package sessionmeta stores backend ownership outside the upstream v4 codec.
// Missing metadata denotes a legacy personal conversation.
package sessionmeta

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/google/uuid"
	"go-bot/enginebridge"
	"go-bot/internal/durablefs"
	"go-bot/internal/localstate"
)

type Record struct {
	Environment map[string]string           `json:"environment,omitempty"`
	SessionID   string                      `json:"sessionId"`
	OwnerScope  string                      `json:"ownerScope"`
	Context     enginebridge.SessionContext `json:"context"`
}
type Store struct {
	Root string
	mu   sync.Mutex
}

func Directory(dataRoot string) string {
	return filepath.Join(dataRoot, ".dsh", "storages", "session-metadata")
}
func Read(dataRoot, id string) (Record, error) { return (&Store{Root: Directory(dataRoot)}).Read(id) }
func (s *Store) Read(id string) (Record, error) {
	if uuid.Validate(id) != nil {
		return Record{}, os.ErrNotExist
	}
	data, err := os.ReadFile(filepath.Join(s.Root, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return Record{SessionID: id, OwnerScope: "personal"}, nil
	}
	if err != nil {
		return Record{}, err
	}
	var r Record
	if err = json.Unmarshal(data, &r); err != nil {
		return Record{}, err
	}
	if r.SessionID != id || r.OwnerScope == "" {
		return Record{}, errors.New("invalid session ownership metadata")
	}
	return r, nil
}
func (s *Store) Write(r Record) error {
	if uuid.Validate(r.SessionID) != nil || r.OwnerScope == "" {
		return errors.New("invalid session ownership metadata")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := durablefs.EnsureDirectory(s.Root); err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return localstate.WritePrivate(filepath.Join(s.Root, r.SessionID+".json"), data)
}

// Environment reads generic per-session process settings. There is no Team
// lookup, token registry or callback into an upper service.
func (s *Store) Environment(id string) []string {
	record, err := s.Read(id)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(record.Environment))
	for key, value := range record.Environment {
		out = append(out, key+"="+value)
	}
	sort.Strings(out)
	return out
}

func (s *Store) ListScope(scope string) ([]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.Root)
	if errors.Is(err, os.ErrNotExist) {
		return []Record{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Record{}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		id := e.Name()[:len(e.Name())-5]
		r, err := s.Read(id)
		if err != nil {
			// Its owner is unknown, so it belongs to no listed scope.
			slog.Warn("session ownership could not be read", "session", id, "error", err)
			continue
		}
		if r.OwnerScope == scope {
			out = append(out, r)
		}
	}
	return out, nil
}
func (s *Store) Delete(id string) error {
	if uuid.Validate(id) != nil {
		return errors.New("invalid session ID")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(filepath.Join(s.Root, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
