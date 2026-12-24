//go:build sim

package connectors

import (
	"context"
	"net/http"
	"slices"
	"sync"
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

// timedFixture has a Todoist account that notes the time of each listing.
type timedFixture struct {
	*fixture
	listed []time.Time   // Guarded by the lock of f.web.
	block  chan struct{} // If set, a listing waits for it.
	busy   chan struct{} // Gets an item when a listing begins to wait.
}

func newTimedFixture(t *testing.T) (*timedFixture, time.Time) {
	t.Helper()
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	f := &timedFixture{fixture: newFixture(t), busy: make(chan struct{}, 1)} // It syncs every hour.
	serve := todo(&[]map[string]any{{"id": "1", "content": "Renew passport"}})
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/tasks" {
			f.listed = append(f.listed, clock.Now())
			if f.block != nil {
				f.busy <- struct{}{}
				<-f.block
			}
		}
		serve(w, r)
	})
	return f, start
}

func (f *timedFixture) add(t *testing.T) Connection {
	t.Helper()
	c, err := f.Add(t.Context(), Input{Service: "todoist", Values: map[string]string{"token": "good"}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// advance fails if something still holds the clock.
func advance(t *testing.T, to time.Time) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := clock.Advance(ctx, to, nil); err != nil {
		t.Fatalf("the clock is held: %v", err)
	}
}

func (f *timedFixture) expect(t *testing.T, want ...time.Time) {
	t.Helper()
	f.web.mu.Lock()
	defer f.web.mu.Unlock()
	if !slices.EqualFunc(f.listed, want, time.Time.Equal) {
		t.Fatalf("synced at %v, want %v", f.listed, want)
	}
}

func TestSyncRunsAtTheTimeItWasRequested(t *testing.T) {
	f, start := newTimedFixture(t)
	if c := f.add(t); !c.CreatedAt.Equal(start) {
		t.Errorf("connected at %s", c.CreatedAt)
	}
	advance(t, start.Add(10*time.Minute))
	f.expect(t, start)

	asked := start.Add(10 * time.Minute)
	if err := f.Sync("todoist"); err != nil {
		t.Fatal(err)
	}
	advance(t, start.Add(time.Hour-time.Second))
	f.expect(t, start, asked)

	// Changed settings start the connection anew.
	changed := clock.Now()
	if _, err := f.Update(t.Context(), "todoist", Input{Index: &[]string{"tasks"}}); err != nil {
		t.Fatal(err)
	}
	advance(t, changed.Add(30*time.Minute))
	f.expect(t, start, asked, changed)

	// So does a restart of the Host.
	restarted := clock.Now()
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	advance(t, restarted.Add(61*time.Minute))
	f.expect(t, start, asked, changed, restarted, restarted.Add(time.Hour))
}

func TestRequestsDuringASyncShareOneMore(t *testing.T) {
	f, start := newTimedFixture(t)
	f.block = make(chan struct{})
	f.add(t)
	<-f.busy
	for range 5 {
		if err := f.Sync("todoist"); err != nil {
			t.Fatal(err)
		}
	}
	close(f.block)
	advance(t, start.Add(30*time.Minute))
	f.expect(t, start, start)
}

// Requests race with the end of the connection. None may go on holding the clock.
func TestRequestsDoNotHoldTheClockAfterTheEnd(t *testing.T) {
	for _, end := range []string{"remove", "close"} {
		t.Run(end, func(t *testing.T) {
			f, start := newTimedFixture(t)
			f.add(t)
			f.mu.Lock()
			ended := f.live["todoist"]
			f.mu.Unlock()
			var requests sync.WaitGroup
			for range 4 {
				requests.Go(func() {
					for ended.ctx.Err() == nil {
						f.poke("todoist")
					}
					for range 50 {
						f.poke("todoist")
					}
				})
			}
			var err error
			if end == "remove" {
				err = f.Remove(t.Context(), "todoist")
			} else {
				err = f.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			requests.Wait()
			f.poke("todoist")
			advance(t, start.Add(24*time.Hour))
		})
	}
}

// A tool server has nothing to sync.
func TestToolServerDoesNotHoldTheClock(t *testing.T) {
	f, start := newTimedFixture(t)
	if _, err := f.Add(t.Context(), Input{Service: "linear", Method: SignIn}); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync("linear"); err != nil {
		t.Fatal(err)
	}
	advance(t, start.Add(24*time.Hour))
}
