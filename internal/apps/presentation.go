package apps

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Presentation is the part of kami.json about looks. Everything has a default, so a
// value that cannot be used is left out and never keeps an App from opening.
type Presentation struct {
	Name     string `json:"name,omitempty"`
	Icon     string `json:"icon,omitempty"`
	Accent   string `json:"accent,omitempty"`   // #rrggbb
	TitleBar string `json:"titleBar,omitempty"` // standard, accent or floating
}

var accentColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Presentation returns nil for an App whose live build says nothing about its looks.
func (s *Store) Presentation(ctx context.Context, id string) (*Presentation, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	return s.look(id)
}

func (s *Store) look(id string) (*Presentation, error) {
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	raw, err := s.manifest(id)
	if errors.Is(err, ErrInvalid) || raw == nil {
		if errors.Is(err, ErrInvalid) {
			err = nil
		}
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	var content map[string]json.RawMessage
	if json.Unmarshal(raw, &content) != nil {
		return nil, nil // The owner hears of a broken kami.json through its jobs.
	}
	text := func(name string, limit int) string {
		var value string
		if json.Unmarshal(content[name], &value) != nil || len(value) > limit {
			return ""
		}
		return strings.TrimSpace(value)
	}
	found := Presentation{Name: text("name", 200), Icon: text("icon", 200), Accent: text("accent", 7), TitleBar: text("titleBar", 20)}
	if !accentColor.MatchString(found.Accent) {
		found.Accent = ""
	}
	if !slices.Contains([]string{"standard", "accent", "floating"}, found.TitleBar) {
		found.TitleBar = ""
	}
	if found == (Presentation{}) {
		return nil, nil
	}
	return &found, nil
}
