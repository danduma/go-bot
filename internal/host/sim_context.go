//go:build sim

package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"kami/harness/agent"
	"kami/internal/localstate"
)

// handedContext is a text for one turn of one chat.
type handedContext struct {
	Name string `json:"name"`
	Text string `json:"text"`
	// After is the turn that was running when the text came, and Turn the one
	// that got it. Both count from one; zero is none.
	After uint64 `json:"after"`
	Turn  uint64 `json:"turn"`
}

// openHanded brings back the texts that no turn has used yet. A run whose text
// was lost with a restart would look like one where Kami ignored it.
func (s *simulation) openHanded(path string) error {
	s.handed, s.handedFile = map[string]*handedContext{}, path
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &s.handed)
	}
	if err != nil {
		return fmt.Errorf("read the texts for the next turns: %w", err)
	}
	return nil
}

// saveHanded is called with mu held.
func (s *simulation) saveHanded() error {
	raw, err := json.Marshal(s.handed)
	if err == nil {
		err = localstate.WritePrivate(s.handedFile, raw)
	}
	if err != nil {
		return fmt.Errorf("save the texts for the next turns: %w", err)
	}
	return nil
}

// hand keeps a text for the next turn that starts in the chat.
func (s *simulation) hand(chat, name, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handed[chat] = &handedContext{Name: name, Text: text, After: s.openTurn(chat)}
	return s.saveHanded()
}

// sections adds the handed text to what Kami itself tells the chat, in every
// step of the one turn it is for.
func (s *simulation) sections(chat string, sections []agent.RuntimeContextSection) []agent.RuntimeContextSection {
	s.mu.Lock()
	defer s.mu.Unlock()
	handed := s.handed[chat]
	if handed == nil {
		return sections
	}
	turn := s.openTurn(chat)
	switch {
	case turn == 0 || turn == handed.After:
		return sections
	case handed.Turn == 0:
		handed.Turn = turn
		s.keepHanded()
	case handed.Turn != turn:
		delete(s.handed, chat)
		s.keepHanded()
		return sections
	}
	return append(sections, agent.RuntimeContextSection{Name: handed.Name, Text: handed.Text, Source: "builtin:session-context"})
}

func (s *simulation) keepHanded() {
	if err := s.saveHanded(); err != nil {
		s.failures.add(err.Error())
	}
}
