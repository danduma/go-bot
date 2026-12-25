package sessionformat

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"kami/internal/durablefs"
	"kami/internal/localstate"
)

// ForgottenStore keeps the cuts of all chats of one account in one file. Open chats
// share it, so a cut counts from their next model request. A nil store has no cuts.
type ForgottenStore struct {
	path    string
	mu      sync.Mutex
	chats   map[string]*ForgottenCuts
	open    map[string]*LiveSession
	unsaved bool
}

func OpenForgotten(path string) (*ForgottenStore, error) {
	store := &ForgottenStore{path: path, chats: make(map[string]*ForgottenCuts), open: make(map[string]*LiveSession)}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &store.chats)
	}
	if err != nil {
		return nil, fmt.Errorf("read what was forgotten: %w", err)
	}
	if store.chats == nil {
		store.chats = make(map[string]*ForgottenCuts)
	}
	return store, nil
}

// Cuts gives the current cuts of a chat, or nil. Another pointer means they changed.
func (s *ForgottenStore) Cuts(id string) *ForgottenCuts {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chats[id]
}

// Find gives the places in a chat that hold a phrase, and changes nothing. read gives
// the stored journal; an open chat is asked itself instead.
func (s *ForgottenStore) Find(id string, read func() ([]Event, error), phrases ForgottenPhrases) ([]ForgottenMatch, error) {
	return s.visit(id, read, phrases, false)
}

// Forget takes the phrases out of what models see of a chat from now on. The file does
// not get the phrases. A chat that is working keeps them in memory until it is done,
// because an answer can still come that a model wrote before.
func (s *ForgottenStore) Forget(id string, read func() ([]Event, error), phrases ForgottenPhrases) ([]ForgottenMatch, error) {
	return s.visit(id, read, phrases, true)
}

func (s *ForgottenStore) visit(id string, read func() ([]Event, error), phrases ForgottenPhrases, save bool) ([]ForgottenMatch, error) {
	if live := s.live(id); live != nil {
		return live.forget(phrases, save)
	}
	events, err := read()
	if err != nil {
		return nil, err
	}
	if live := s.live(id); live != nil { // It was opened in the meantime.
		return live.forget(phrases, save)
	}
	inbox, err := FoldInbox(events)
	if err != nil {
		return nil, err
	}
	return s.cut(id, events, slices.Concat(inbox.NextTurn, inbox.NextStep), phrases, save)
}

func (s *ForgottenStore) cut(id string, events []Event, waiting []json.RawMessage, phrases ForgottenPhrases, save bool) ([]ForgottenMatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cuts, matches := s.chats[id].find(events, waiting, phrases)
	if !save {
		return matches, nil
	}
	if slices.ContainsFunc(matches, func(match ForgottenMatch) bool { return match.Kind != ForgottenTitle }) {
		s.chats[id], s.unsaved = cuts, true
	}
	return matches, s.saveLocked()
}

// Copy gives a chat that starts with another chat's events their cuts. through is the
// last event that was copied.
func (s *ForgottenStore) Copy(from, to string, through uint64) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cuts := s.chats[from]
	if cuts == nil {
		return nil
	}
	copied := &ForgottenCuts{Seqs: make(map[uint64]ForgottenCut), Queued: maps.Clone(cuts.Queued)}
	for seq, cut := range cuts.Seqs {
		if seq <= through {
			copied.Seqs[seq] = cut
		}
	}
	s.chats[to], s.unsaved = copied, true
	return s.saveLocked()
}

// saveLocked keeps cuts that could not be written, so that they count at once and are
// written with the next ones.
func (s *ForgottenStore) saveLocked() error {
	if !s.unsaved {
		return nil
	}
	data, err := json.Marshal(s.chats)
	if err != nil {
		return err
	}
	if err := durablefs.EnsureDirectory(filepath.Dir(s.path)); err != nil {
		return err
	}
	if err := localstate.WritePrivate(s.path, data); err != nil {
		return err
	}
	s.unsaved = false
	return nil
}

func (s *ForgottenStore) live(id string) *LiveSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open[id]
}

func (s *ForgottenStore) opened(session *LiveSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open[session.header.ID] = session
}

func (s *ForgottenStore) closed(session *LiveSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open[session.header.ID] == session {
		delete(s.open, session.header.ID)
	}
}

// UseForgotten takes what the owner had Kami forget out of the model's view of this
// Session. Call it before the Session is used. Lock order: Session, then store.
func (s *LiveSession) UseForgotten(store *ForgottenStore) {
	if store == nil {
		return
	}
	s.mu.Lock()
	s.forgotten = store
	id := s.header.ID
	s.surface.forgotten = func() *ForgottenCuts { return store.Cuts(id) }
	s.mu.Unlock()
	store.opened(s)
}

// Forgotten gives the current cuts. Another pointer means that a request built
// before has to be built again.
func (s *LiveSession) Forgotten() *ForgottenCuts {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.forgotten.Cuts(s.header.ID)
}

// ModelEvents is Events for text that goes to a model.
func (s *LiveSession) ModelEvents() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ModelEvents(cloneV4Events(s.events), s.forgotten.Cuts(s.header.ID))
}

// ModelMessage is a claimed message, before it has its event, for text that goes to
// a model. The journal gets the owner's words.
func (s *LiveSession) ModelMessage(message json.RawMessage) json.RawMessage {
	if cuts := s.Forgotten(); cuts != nil {
		if cut, found := cuts.Queued[forgottenID(message)]; found {
			return cut.apply(message)
		}
	}
	return message
}

// ModelAnswer is the answer of the turn that just ended, for text that goes to
// another model. The owner can have had Kami forget something while it was written.
func (s *LiveSession) ModelAnswer(answer string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	cuts := s.forgotten.Cuts(s.header.ID)
	if answer == "" || cuts == nil {
		return answer
	}
	for _, event := range slices.Backward(s.events) {
		if event.Type != "assistant/message" {
			continue
		}
		cut, found := cuts.Seqs[event.Seq]
		message, _, err := eventMessage(event)
		if !found || err != nil {
			return answer
		}
		var left struct{ Content []struct{ Type, Text string } }
		_ = json.Unmarshal(cut.apply(message), &left)
		answer = ""
		for _, block := range left.Content {
			if block.Type == "text" {
				answer += block.Text
			}
		}
		return answer
	}
	return answer
}

// NewModelSurface is an empty surface with the same cuts, for replaying this Session.
func (s *LiveSession) NewModelSurface() *SurfaceState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &SurfaceState{projected: make(map[uint64]json.RawMessage), forgotten: s.surface.forgotten}
}

func (s *LiveSession) forget(phrases ForgottenPhrases, save bool) ([]ForgottenMatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if save && s.workingLocked() {
		s.forgetting = append(s.forgetting, phrases)
	}
	return s.forgotten.cut(s.header.ID, s.events, slices.Concat(s.inbox.NextTurn, s.inbox.NextStep), phrases, save)
}

// workingLocked reports an open turn or compaction, whose model can still answer
// from what it was sent before.
func (s *LiveSession) workingLocked() bool {
	compacted := false
	for _, event := range slices.Backward(s.events) {
		switch event.Type {
		case "turn/start":
			return true
		case "turn/end", "session/end-seed":
			return false
		case "compaction/end":
			compacted = true
		case "compaction/start":
			if !compacted {
				return true
			}
			compacted = false
		}
	}
	return false
}

// forgetAppendedLocked cuts what a model wrote from a request of before the
// forgetting. What the owner says now is new and stays.
func (s *LiveSession) forgetAppendedLocked(events []Event) {
	for _, event := range events {
		if len(s.forgetting) == 0 {
			return
		}
		if !fromOwner(event) {
			for _, phrases := range s.forgetting {
				if _, err := s.forgotten.cut(s.header.ID, []Event{event}, nil, phrases, true); err != nil {
					slog.Error("save what was forgotten", "session", s.header.ID, "error", err)
				}
			}
		}
		if (event.Type == "turn/end" || event.Type == "compaction/end") && !s.workingLocked() {
			s.forgetting = nil
		}
	}
}

func fromOwner(event Event) bool {
	if event.Type != "user/message" {
		return false
	}
	var message struct{ Source struct{ Kind string } }
	return json.Unmarshal(event.Data, &message) == nil && (message.Source.Kind == "user" || message.Source.Kind == "user-question-reply")
}
