package apps

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type State struct {
	Sequence      string `json:"sequence"`
	DataUpdatedAt string `json:"dataUpdatedAt"`
}

func (s *Store) State(ctx context.Context, id string) (State, error) {
	var state State
	v, e := s.Get(ctx, id)
	if e != nil {
		return state, e
	}
	var d Data
	e = s.db.QueryRowContext(ctx, "SELECT revision,updated_at FROM data WHERE app_id=?", id).Scan(&d.Revision, &d.UpdatedAt)
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrNotFound
	}
	if e != nil {
		return state, e
	}
	state.Sequence = fmt.Sprintf("%d:%d:%s", v.Version, d.Revision, v.UpdatedAt)
	state.DataUpdatedAt = d.UpdatedAt
	return state, nil
}
