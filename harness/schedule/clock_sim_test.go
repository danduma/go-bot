//go:build sim

package schedule

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/harness/failure"
)

func startSimulatedService(t *testing.T, path string, delivered *[]string) (*Service, context.Context) {
	t.Helper()
	service, err := NewHostService(FileStore{Path: path}, noOpHostPrepare, func(_ context.Context, session, _ string) (string, error) {
		*delivered = append(*delivered, session+" "+clock.Now().UTC().Format("02 15:04"))
		return fmt.Sprintf("message-%d", len(*delivered)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	return service, ctx
}

func TestJumpDeliversEveryScheduleAtItsOwnTime(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	path := filepath.Join(t.TempDir(), "schedule.json")
	var delivered []string
	service, ctx := startSimulatedService(t, path, &delivered)
	if _, err := service.CreateFor(ctx, "repeat", func(now time.Time) (Record, error) {
		return NewEvery("repeat", "Repeat", "Every six hours", 6*3600, now)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateFor(ctx, "once", func(now time.Time) (Record, error) {
		return NewAfter("once", "Once", "After eight hours", 8*3600, now)
	}); err != nil {
		t.Fatal(err)
	}
	if err := clock.Advance(ctx, start.Add(24*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"repeat 04 14:00", "once 04 16:00", "repeat 04 20:00", "repeat 05 02:00", "repeat 05 08:00"}
	if !slices.Equal(delivered, want) {
		t.Fatalf("delivered %q, want %q", delivered, want)
	}
	tasks, err := service.ListFor("repeat")
	if err != nil || len(tasks) != 1 || !strings.HasPrefix(tasks[0].LastDelivery.DeliveredAt, "2031-03-05T08:00:00") {
		t.Fatalf("receipt has the wrong time: %+v %v", tasks, err)
	}

	// A restarted service goes on from its file.
	service.Close()
	delivered = nil
	_, ctx = startSimulatedService(t, path, &delivered)
	if err := clock.Advance(ctx, start.Add(30*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(delivered, []string{"repeat 05 14:00"}) {
		t.Fatalf("after a restart: %q", delivered)
	}
}

// The service hears of a new task in another goroutine. A jump right after must
// not get there first, or the task would run at the end of the jump.
func TestJumpRightAfterCreatingASchedule(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	var delivered []string
	service, ctx := startSimulatedService(t, filepath.Join(t.TempDir(), "schedule.json"), &delivered)
	for day := range 10 {
		now := start.AddDate(0, 0, day)
		id := fmt.Sprintf("task-%d", day)
		if _, err := service.CreateFor(ctx, id, func(now time.Time) (Record, error) {
			return NewAfter(id, "Once", "After an hour", 3600, now)
		}); err != nil {
			t.Fatal(err)
		}
		if err := clock.Advance(ctx, now.AddDate(0, 0, 1), nil); err != nil {
			t.Fatal(err)
		}
		if want := id + " " + now.Format("02") + " 09:00"; len(delivered) != day+1 || delivered[day] != want {
			t.Fatalf("delivered %q, want %q last", delivered, want)
		}
	}
}

// A reminder is held while the chat still works on the last one, for days if
// that waits for the owner. The clock must not stop to ask all the time, and
// the reminder must go on at the moment the chat is done.
func TestJumpDoesNotStopForAHeldReminder(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	var busy atomic.Bool
	var asked atomic.Int64
	var delivered []string
	service, err := NewHostService(FileStore{Path: filepath.Join(t.TempDir(), "schedule.json")}, noOpHostPrepare, func(context.Context, string, string) (string, error) {
		busy.Store(true)
		delivered = append(delivered, clock.Now().UTC().Format("02 15:04"))
		return fmt.Sprintf("message-%d", len(delivered)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	service.ConfigureDelivery(Limits{}, func(_ context.Context, _ Receipt, recovering bool) (bool, error) {
		asked.Add(1)
		return !recovering && busy.Load(), nil
	}, nil)
	if err := service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	if _, err := service.CreateFor(t.Context(), "chat", func(now time.Time) (Record, error) {
		return NewEvery("repeat", "Repeat", "Every hour", 3600, now)
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := clock.Advance(ctx, start.Add(30*24*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"04 09:00"}; !slices.Equal(delivered, want) || asked.Load() > 100 {
		t.Fatalf("delivered %q and asked %d times", delivered, asked.Load())
	}
	busy.Store(false)
	service.ExecutionEnded()
	if err := clock.Advance(ctx, start.Add(30*24*time.Hour+90*time.Minute), nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"04 09:00", "03 08:00"}; !slices.Equal(delivered, want) {
		t.Fatalf("after the chat was done: %q, want %q", delivered, want)
	}
}

// A reminder that is delivered later, after another attempt, was still late.
func TestAReminderThatIsNotDeliveredIsAFailure(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	var got []string
	receive := func(text string) { got = append(got, text) }
	failure.Receiver.Store(&receive)
	t.Cleanup(func() { failure.Receiver.Store(nil) })
	broken := true
	service, err := NewHostService(FileStore{Path: filepath.Join(t.TempDir(), "schedule.json")}, noOpHostPrepare, func(context.Context, string, string) (string, error) {
		if broken {
			broken = false
			return "", errors.New("the chat cannot be opened")
		}
		return "message", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	if _, err := service.CreateFor(t.Context(), "chat", func(now time.Time) (Record, error) {
		return NewAfter("once", "Once", "After an hour", 3600, now)
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := clock.Advance(ctx, start.Add(24*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0], "the chat cannot be opened") || !strings.Contains(got[0], "once") {
		t.Fatalf("%q", got)
	}
}
