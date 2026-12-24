//go:build sim

package connectors

import (
	"net/http"
	"testing"
	"time"

	"kami/harness/clock"
)

func TestSyncFollowsTheSimulatedClock(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	f := newFixture(t) // It syncs every hour.
	tasks := []map[string]any{{"id": "1", "content": "Renew passport"}, {"id": "2", "content": "Buy milk"}}
	listed := []time.Time{} // Guarded by the lock of f.web.
	serve := todo(&tasks)
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/tasks" {
			listed = append(listed, clock.Now())
		}
		serve(w, r)
	})
	if _, err := f.Add(t.Context(), Input{Service: "todoist", Values: map[string]string{"token": "good"}}); err != nil {
		t.Fatal(err)
	}
	until(t, "index", func() bool { c, _ := f.get(t, "todoist"); return len(c.Indexed) == 1 && !c.Syncing })

	// Time has not moved, but this is another run, so the deleted task goes.
	f.web.mu.Lock()
	tasks = tasks[:1]
	f.web.mu.Unlock()
	if c := f.synced(t, "todoist"); c.Indexed[0].Items != 1 || !c.Indexed[0].At.Equal(start) {
		t.Fatalf("%+v", c.Indexed)
	}

	f.web.mu.Lock()
	listed = nil
	f.web.mu.Unlock()
	if err := clock.Advance(t.Context(), start.Add(3*time.Hour+30*time.Minute), nil); err != nil {
		t.Fatal(err)
	}
	f.web.mu.Lock()
	defer f.web.mu.Unlock()
	if len(listed) != 3 || !listed[0].Equal(start.Add(time.Hour)) || !listed[2].Equal(start.Add(3*time.Hour)) {
		t.Fatalf("synced at %v", listed)
	}
	if c, _ := f.get(t, "todoist"); !c.Indexed[0].At.Equal(start.Add(3 * time.Hour)) {
		t.Fatalf("%+v", c.Indexed)
	}
}
