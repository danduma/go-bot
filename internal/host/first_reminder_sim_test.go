//go:build sim

package host

import (
	"context"
	"testing"
	"time"

	"kami/harness/clock"
)

// The Host looks by itself, also when the owner first opens Kami after it started.
func TestTheFirstReminderComesAfterADay(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	d := newReminderDesk(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); d.run(ctx) }()
	defer func() { cancel(); <-done }()
	advance := func(after time.Duration) {
		t.Helper()
		if err := clock.Advance(t.Context(), start.Add(after), nil); err != nil {
			t.Fatal(err)
		}
	}
	advance(3 * time.Hour)
	d.greet(t, "de")
	advance(26*time.Hour + 59*time.Minute)
	if rows := d.notices(); len(rows) != 0 {
		t.Fatalf("too early: %+v", rows)
	}
	advance(27 * time.Hour)
	if rows := d.notices(); len(rows) != 1 {
		t.Fatalf("after a day: %+v", rows)
	}
	advance(90 * 24 * time.Hour)
	if rows := d.notices(); len(rows) != 1 {
		t.Fatalf("repeated: %+v", rows)
	}
	<-done // Nothing is left to wait for.
}
