package apps

import (
	"context"
	"encoding/json"
)

// View is the published client view, without TSX source or build history.
// Chat previews and full App pages share this cached payload.
type View struct {
	App  App    `json:"app"`
	HTML string `json:"html"`
	Data Data   `json:"data"`
}

func (s *Store) View(ctx context.Context, id string) (View, error) {
	v := View{Data: Data{Value: json.RawMessage(`{}`)}}
	var err error
	if v.App, err = s.Get(ctx, id); err != nil {
		return v, err
	}
	if v.HTML, err = s.livePage(&v.App); err != nil {
		return v, err
	}
	v.Data, err = s.ReadData(ctx, id)
	v.App.Position = v.Data.Revision
	return v, err
}
