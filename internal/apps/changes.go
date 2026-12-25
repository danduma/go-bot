package apps

import "log/slog"

// Change is what clients hear after an App changed. Without an App it asks them
// to read the whole list again.
type Change struct {
	App   string `json:"app,omitempty"`
	Build string `json:"build,omitempty"`
	// Position is the revision of the App's data. Only a deletion has none.
	Position *int64 `json:"position,omitempty"`
	Deleted  bool   `json:"deleted,omitempty"`
	// published tells one publication from another, also if only the source changed.
	published string
}

// OnChange sets who hears about each saved change, in the order they were saved.
// The listener runs while other changes wait, so it must not call the Store.
func (s *Store) OnChange(tell func(Change)) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	s.tell = tell
}

// emit needs changeMu, taken before the change was saved.
func (s *Store) emit(change Change) {
	if s.tell != nil {
		s.tell(change)
	}
}

func (s *Store) announce(id string, position int64) {
	index, err := s.index(id)
	if err != nil {
		slog.Error("announce an App change", "app", id, "error", err)
		s.emit(Change{})
		return
	}
	s.emit(Change{App: id, Build: index.live(), Position: &position, published: index.published()})
}
