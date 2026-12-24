//go:build sim

package board

import (
	"testing"
	"time"

	"kami/harness/clock"
)

func TestPagesShowTheSimulatedDate(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	store, _ := open(t)
	if _, err := run(t, store, "goals", `{"operation":"create","title":"Trip","category":"other"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, store, "feed", `{"operation":"post","title":"News","body":"Text"}`); err != nil {
		t.Fatal(err)
	}
	if err := store.AddNotice("chat", "Hello"); err != nil {
		t.Fatal(err)
	}
	state := store.Snapshot()
	for what, at := range map[string]int64{"goal": state.Goals[0].CreatedAt, "post": state.Feed[0].CreatedAt, "notice": state.Notices[0].CreatedAt} {
		if at != start.UnixMilli() {
			t.Errorf("%s was created at %s", what, time.UnixMilli(at).UTC())
		}
	}
}
