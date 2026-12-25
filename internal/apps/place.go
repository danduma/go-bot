package apps

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// maxTile is in characters: the line stands under a small icon.
const maxTile = 40

func (s *Store) checkTopic(slug string) error {
	if slug == "" || s.CheckTopic == nil {
		return nil
	}
	if err := s.CheckTopic(slug); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

// SetTopic puts the App in a topic, or in none for an empty slug.
func (s *Store) SetTopic(ctx context.Context, id, slug string) (App, error) {
	if err := s.checkTopic(slug); err != nil {
		return App{}, err
	}
	return s.setPlace(ctx, id, "topic", slug, func(app App) string { return app.Topic })
}

// SetTile sets the short live line that Kami shows with the App's icon. The App wrote it,
// so it is text to show and nothing else.
func (s *Store) SetTile(ctx context.Context, id, text string) (App, error) {
	text = strings.Join(strings.Fields(strings.ToValidUTF8(text, "")), " ")
	if runes := []rune(text); len(runes) > maxTile {
		text = strings.TrimSpace(string(runes[:maxTile]))
	}
	return s.setPlace(ctx, id, "tile", text, func(app App) string { return app.Tile })
}

// setPlace leaves the time of the last change alone, which orders the list of Apps.
func (s *Store) setPlace(ctx context.Context, id, column, value string, current func(App) string) (App, error) {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	app, err := s.Get(ctx, id)
	if err != nil || current(app) == value {
		return app, err
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO app_places(app_id,"+column+") VALUES(?,?) ON CONFLICT(app_id) DO UPDATE SET "+column+"=excluded."+column, id, value); err != nil {
		return app, err
	}
	s.announce(id, app.Position)
	return s.Get(ctx, id)
}

func (s *Store) placeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PATCH /v1/apps/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Topic *string `json:"topic"`
		}
		if err := decodeLimit(w, r, &in, 4<<10); err != nil || in.Topic == nil {
			respond(w, nil, ErrInvalid)
			return
		}
		app, err := s.SetTopic(r.Context(), r.PathValue("id"), *in.Topic)
		respond(w, app, err)
	})
	// A page reaches this through its client, and a job through its own socket. Both are
	// bound to their App.
	mux.HandleFunc("PUT /v1/apps/{id}/tile", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Text string `json:"text"`
		}
		if err := decodeLimit(w, r, &in, 4<<10); err != nil {
			respond(w, nil, err)
			return
		}
		app, err := s.SetTile(r.Context(), r.PathValue("id"), in.Text)
		respond(w, app, err)
	})
}
