package apps

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
)

// An App has one chat of its own, made with it, for using and changing it. The Host keeps
// the chat itself.

var chatSpace = uuid.NewSHA1(uuid.NameSpaceOID, []byte("kami-app-chat"))

// ChatOf is the session of an App's chat. It follows from the App's ID, so no App can lose
// its chat or have two of them.
func ChatOf(id string) string { return uuid.NewSHA1(chatSpace, []byte(id)).String() }

// ByChat returns the App that a chat belongs to, or ErrNotFound for any other chat.
func (s *Store) ByChat(ctx context.Context, chat string) (App, error) {
	ids, err := s.ids(ctx)
	if err != nil {
		return App{}, err
	}
	for _, id := range ids {
		if ChatOf(id) == chat {
			return s.Get(ctx, id)
		}
	}
	return App{}, ErrNotFound
}

func (s *Store) ids(ctx context.Context) (ids []string, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM apps")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// makeChat needs changeMu and appMu free. The App is saved and works without its chat, which the
// Host makes again when it is first needed.
func (s *Store) makeChat(ctx context.Context, app App) {
	if s.MakeChat == nil {
		return
	}
	if err := s.MakeChat(ctx, app); err != nil {
		slog.Error("make the chat of an App", "app", app.ID, "error", err)
	}
}
