//go:build sim

package apps

import (
	"encoding/json"
	"testing"
	"time"

	"kami/harness/clock"
)

func TestAppDatesFollowTheSimulatedClock(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	s, _ := testStore(t)
	app, err := s.Create(t.Context(), "Trip", "")
	if err != nil || app.UpdatedAt != start.Format(timestampLayout) {
		t.Fatalf("%+v %v", app, err)
	}
	later := start.Add(26 * time.Hour)
	if err := clock.Advance(t.Context(), later, nil); err != nil {
		t.Fatal(err)
	}
	data, err := writeTestRecord(s, t.Context(), app.ID, recordSnapshot{Value: json.RawMessage(`{"notes":"pack"}`)})
	if err != nil || data.UpdatedAt != later.Format(timestampLayout) {
		t.Fatalf("%+v %v", data, err)
	}
}
