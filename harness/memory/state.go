package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"kami/internal/durablefs"
)

// state is what the folder remembers beside the notes. It is no knowledge, so it is
// kept outside of them.
type state struct {
	// Zone is where the owner was last, for work that they do not start themselves.
	Zone   string   `json:"zone,omitempty"`
	Raised []raised `json:"raised,omitempty"`
	// Upkept are the revisions of the notes as the last upkeep left them, by path.
	Upkept map[string]string `json:"upkept,omitempty"`
	// Summaries are what the upkeep wrote into the notes of topics, by path.
	Summaries map[string]written `json:"summaries,omitempty"`
}

// written tells the sentences of the upkeep in a topic's note from those of others. It
// has only hashes, so that nothing the owner has Kami forget stays here.
type written struct {
	Own []string `json:"own,omitempty"`
	// Kept is what others wrote and the upkeep has made a part of its own sentences.
	Kept []phrase `json:"kept,omitempty"`
}

type phrase struct {
	Hash  string `json:"hash"`
	Words int    `json:"words"`
}

func (s state) clone() state {
	s.Raised, s.Upkept, s.Summaries = slices.Clone(s.Raised), maps.Clone(s.Upkept), maps.Clone(s.Summaries)
	return s
}

// raised is a clash that Kami was told of, with the dates of both sides.
type raised struct {
	A      string `json:"a"`
	ADates string `json:"aDates"`
	B      string `json:"b"`
	BDates string `json:"bDates"`
}

func (r raised) same(other raised) bool {
	return r == other || r == raised{other.B, other.BDates, other.A, other.ADates}
}

// loadState reads the state. The lock is held.
func (f *Folder) loadState() (state, error) {
	if f.State == "" {
		return f.state.clone(), nil
	}
	data, err := os.ReadFile(f.State)
	if errors.Is(err, fs.ErrNotExist) {
		return state{}, nil
	} else if err != nil {
		return state{}, err
	}
	var s state
	if err := json.Unmarshal(data, &s); err != nil {
		// At worst a clash is told a second time.
		slog.Warn("start a new list of clashes", "file", f.State, "error", err)
		return state{}, nil
	}
	return s, nil
}

// changeState saves a change of the state. The lock is held.
func (f *Folder) changeState(change func(*state)) error {
	s, err := f.loadState()
	if err != nil {
		return fmt.Errorf("read the clashes: %w", err)
	}
	next := s.clone()
	change(&next)
	if reflect.DeepEqual(s, next) {
		return nil
	}
	if f.State == "" {
		f.state = next
		return nil
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	folder := filepath.Dir(f.State)
	if err := durablefs.EnsureDirectory(folder); err != nil {
		return err
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	if err := errors.Join(writeFile(root, filepath.Base(f.State), append(data, '\n')), root.Close()); err != nil {
		return fmt.Errorf("save the clashes: %w", err)
	}
	return nil
}

// zoneOf is the zone of dates that name none: where the owner is, or was last.
func (f *Folder) zoneOf(source Source) *time.Location {
	if source.Zone != nil {
		if err := f.changeState(func(s *state) { s.Zone = source.Zone.String() }); err != nil {
			slog.Warn("remember the owner's time zone", "error", err)
		}
		return source.Zone
	}
	s, err := f.loadState()
	if err != nil {
		slog.Warn("read the owner's time zone", "error", err)
	} else if zone, err := time.LoadLocation(s.Zone); s.Zone != "" && err == nil {
		return zone
	}
	return time.Local
}
