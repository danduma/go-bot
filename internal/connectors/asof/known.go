//go:build sim

package asof

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
)

// Known writes every version of every calendar entry that a run can be shown,
// each with the first moment at which it is, one JSON object to a line. The check
// after a run needs it, to tell what the model got too early from what it could
// know.
func Known(path string, out io.Writer) (err error) {
	a, err := openArchive(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, a.db.Close()) }()
	lines := json.NewEncoder(out)
	for _, e := range a.events {
		moments := []int64{e.created}
		for _, v := range e.versions {
			moments = append(moments, v.from)
		}
		for _, i := range e.instances {
			moments = append(moments, i.updated)
		}
		for _, own := range e.single {
			moments = append(moments, own.created)
			for _, v := range own.versions {
				moments = append(moments, v.from)
			}
		}
		slices.Sort(moments)
		seen := map[string]bool{}
		for _, now := range slices.Compact(moments) {
			shown := e.dates(now)
			if v, _ := e.at(now); v.body != nil {
				shown = append(shown, v)
			}
			for _, v := range shown {
				raw, err := json.Marshal(v.body)
				if err != nil {
					return err
				}
				if seen[string(raw)] {
					continue
				}
				seen[string(raw)] = true
				if err := lines.Encode(map[string]any{"since": now, "body": json.RawMessage(raw)}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
