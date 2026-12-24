//go:build sim

package goal

import (
	"testing"
	"time"

	"kami/harness/clock"
	"kami/harness/session"
)

func TestGoalShowsTheSimulatedDate(t *testing.T) {
	now := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(now))
	nextDay := func() {
		t.Helper()
		now = now.Add(24 * time.Hour)
		if err := clock.Advance(t.Context(), now, nil); err != nil {
			t.Fatal(err)
		}
	}
	live, journal := nativeGoalSession(t)
	service, err := NewNative(live)
	if err != nil {
		t.Fatal(err)
	}
	created := now.UnixMilli()
	view, err := service.Create(t.Context(), "Finish report", 3)
	if err != nil || view.CreatedAt != created || view.UpdatedAt != created {
		t.Fatalf("created %+v, %v", view, err)
	}
	nextDay()
	objective := "Finish the long report"
	view, err = service.Edit(t.Context(), sessionformat.GoalRef{ID: view.Goal.ID, Revision: view.Goal.Revision}, &objective, nil)
	if err != nil || view.CreatedAt != created || view.UpdatedAt != now.UnixMilli() {
		t.Fatalf("edited %+v, %v", view, err)
	}
	nextDay()
	if _, err := service.Clear(t.Context(), sessionformat.GoalRef{ID: view.Goal.ID, Revision: view.Goal.Revision}); err != nil {
		t.Fatal(err)
	}
	change, err := sessionformat.DecodeGoalChange(journal.events[len(journal.events)-1].Data)
	if err != nil || change.ClearedAt != now.UnixMilli() {
		t.Fatalf("cleared %+v, %v", change, err)
	}
}
