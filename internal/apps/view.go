package apps

import (
	"context"
	"encoding/json"
)

// View is the published client view, without TSX source or build history.
// Chat previews and full App pages share this cached payload.
type View struct {
	App   App    `json:"app"`
	HTML  string `json:"html"`
	Data  Data   `json:"data"`
	State State  `json:"state"`
}

func (s *Store) View(ctx context.Context, id string) (View, error) {
	metadata, err := s.Get(ctx, id)
	v := View{App: metadata, Data: Data{Value: json.RawMessage(`{}`)}}
	if err != nil {
		return v, err
	}
	v.Data, err = s.ReadData(ctx, id)
	if err != nil {
		return v, err
	}
	if metadata.Published {
		r, e := s.Application(ctx, id)
		if e != nil {
			return v, e
		}
		v.HTML = r.HTML
	}
	v.State, err = s.State(ctx, id)
	return v, err
}
