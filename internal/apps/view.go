package apps

import (
	"context"
)

// View is the published client view, without TSX source or build history.
// Chat previews and full App pages share this cached payload.
type View struct {
	App  App    `json:"app"`
	HTML string `json:"html"`
	// Presentation is how the live build's kami.json wants the App to look in Kami.
	Presentation *Presentation `json:"presentation,omitempty"`
}

func (s *Store) View(ctx context.Context, id string) (View, error) {
	v := View{}
	var err error
	if v.App, err = s.Get(ctx, id); err != nil {
		return v, err
	}
	if v.HTML, err = s.livePage(&v.App); err != nil {
		return v, err
	}
	if v.Presentation, err = s.Presentation(ctx, id); err != nil {
		return v, err
	}
	v.App.Position, err = s.RecordPosition(ctx, id)
	return v, err
}
