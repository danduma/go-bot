//go:build sim

package clock_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kami/harness/clock"
)

var day = time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)

func start(t *testing.T) context.Context {
	t.Helper()
	t.Cleanup(clock.Start(day))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func advance(t *testing.T, ctx context.Context, by time.Duration) {
	t.Helper()
	to := clock.Now().Add(by)
	if err := clock.Advance(ctx, to, nil); err != nil {
		t.Fatal(err)
	}
	if !clock.Now().Equal(to) {
		t.Fatalf("clock is at %s, not %s", clock.Now(), to)
	}
}

// journal records what ran and what the clock said while it did.
type journal struct {
	mu   sync.Mutex
	rows []string
}

func (j *journal) add(name string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.rows = append(j.rows, name+" "+clock.Now().UTC().Format("02 15:04"))
}

func (j *journal) expect(t *testing.T, rows ...string) {
	t.Helper()
	j.mu.Lock()
	defer j.mu.Unlock()
	if !slices.Equal(j.rows, rows) {
		t.Fatalf("got  %q\nwant %q", j.rows, rows)
	}
}

// after runs work once, when the timer fires.
func after(t *testing.T, d time.Duration, work func()) *clock.Timer {
	timer := clock.NewTimer(d)
	go func() {
		select {
		case at := <-timer.C:
			if !at.Equal(clock.Now()) {
				t.Errorf("timer sent %s at %s", at, clock.Now())
			}
			time.Sleep(5 * time.Millisecond) // Time must wait for slow work.
			work()
			timer.Stop()
		case <-t.Context().Done():
		}
	}()
	return timer
}

func TestJumpFiresTimersInOrderAtTheirOwnTime(t *testing.T) {
	ctx := start(t)
	var j journal
	after(t, 20*time.Hour, func() { j.add("late") })
	after(t, 2*time.Hour, func() { j.add("early") })
	after(t, 2*time.Hour, func() { j.add("same time, set later") })
	after(t, 25*time.Hour, func() { j.add("tomorrow") })
	advance(t, ctx, 24*time.Hour)
	j.expect(t, "early 04 10:00", "same time, set later 04 10:00", "late 05 04:00")
	advance(t, ctx, time.Hour)
	j.expect(t, "early 04 10:00", "same time, set later 04 10:00", "late 05 04:00", "tomorrow 05 09:00")
}

func TestTimerSetByATimerFiresInTheSameJump(t *testing.T) {
	ctx := start(t)
	var j journal
	after(t, time.Hour, func() {
		j.add("first")
		after(t, time.Hour, func() { j.add("inner") })
		after(t, 48*time.Hour, func() { j.add("beyond") })
	})
	after(t, 3*time.Hour, func() { j.add("last") })
	advance(t, ctx, 24*time.Hour)
	j.expect(t, "first 04 09:00", "inner 04 10:00", "last 04 11:00")
}

func TestJumpGivesEachRepeatItsTurn(t *testing.T) {
	ctx := start(t)
	var j journal
	timer := clock.NewTimer(6 * time.Hour)
	go func() {
		for {
			select {
			case <-timer.C:
				j.add("repeat")
				timer.Reset(6 * time.Hour)
			case <-t.Context().Done():
				return
			}
		}
	}()
	advance(t, ctx, 24*time.Hour)
	j.expect(t, "repeat 04 14:00", "repeat 04 20:00", "repeat 05 02:00", "repeat 05 08:00")
}

func TestStopAndReset(t *testing.T) {
	ctx := start(t)
	stopped, moved := clock.NewTimer(time.Hour), clock.NewTimer(time.Hour)
	if !stopped.Stop() || stopped.Stop() || !moved.Reset(3*time.Hour) {
		t.Fatal("wrong report of an active timer")
	}
	advance(t, ctx, 2*time.Hour)
	select {
	case <-stopped.C:
		t.Fatal("a stopped timer fired")
	case <-moved.C:
		t.Fatal("a moved timer fired at its old time")
	default:
	}
	// Nobody has received this firing yet, so Stop still prevents it.
	unread := clock.NewTimer(0)
	if !unread.Stop() {
		t.Fatal("an unread firing was not stopped")
	}
	select {
	case <-unread.C:
		t.Fatal("received a firing after Stop")
	default:
	}
	if stopped.Reset(time.Hour) {
		t.Fatal("a stopped timer was active")
	}
	var j journal
	go func() { <-stopped.C; j.add("again"); stopped.Stop() }()
	go func() { <-moved.C; j.add("moved"); moved.Stop() }()
	if err := clock.Advance(ctx, day.Add(150*time.Minute), nil); err != nil {
		t.Fatal(err)
	}
	j.expect(t)
	stopped.Reset(45 * time.Minute) // From half past ten.
	advance(t, ctx, 24*time.Hour)
	j.expect(t, "moved 04 11:00", "again 04 11:15")
}

func TestZeroAndNegativeDelaysFireWithoutAJump(t *testing.T) {
	ctx := start(t)
	for _, delay := range []time.Duration{0, -time.Hour} {
		timer := clock.NewTimer(delay)
		if at := <-timer.C; !at.Equal(day) {
			t.Fatalf("fired at %s", at)
		}
		timer.Reset(delay)
		if at := <-timer.C; !at.Equal(day) {
			t.Fatalf("fired again at %s", at)
		}
		timer.Stop()
	}
	advance(t, ctx, time.Hour)
}

func TestTimeWaitsForHeldAndSettlingWork(t *testing.T) {
	ctx := start(t)
	release := clock.Hold()
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := clock.Advance(short, day.Add(time.Hour), nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("time moved during held work: %v", err)
	}
	if !clock.Now().Equal(day) {
		t.Fatalf("clock is at %s", clock.Now())
	}
	release()
	release() // Harmless.

	// The timer hands its work to a goroutine that the clock does not know.
	var j journal
	var turns sync.WaitGroup
	for _, hours := range []int{1, 2, 3} {
		after(t, time.Duration(hours)*time.Hour, func() {
			turns.Go(func() {
				time.Sleep(5 * time.Millisecond)
				j.add("turn")
			})
		})
	}
	more := true
	settle := func(context.Context) error {
		turns.Wait()
		if more { // Work that begins while settling is waited for as well.
			more = false
			release := clock.Hold()
			turns.Go(func() { j.add("more"); release() })
		}
		return nil
	}
	if err := clock.Advance(ctx, day.Add(24*time.Hour), settle); err != nil {
		t.Fatal(err)
	}
	j.expect(t, "more 04 08:00", "turn 04 09:00", "turn 04 10:00", "turn 04 11:00")

	failure := errors.New("not idle")
	if err := clock.Advance(ctx, day.Add(48*time.Hour), func(context.Context) error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("settle failed with %v", err)
	}
}

func TestClockRefusesToGoBack(t *testing.T) {
	if err := clock.Advance(t.Context(), time.Now().Add(time.Hour), nil); err == nil {
		t.Fatal("moved the real clock")
	}
	ctx := start(t)
	if err := clock.Advance(ctx, day.Add(-time.Second), nil); err == nil {
		t.Fatal("went back")
	}
	if err := clock.Advance(ctx, day, nil); err != nil {
		t.Fatal(err)
	}
}

// Run with -race. Every timer that is not stopped fires, never early, and time
// never runs backwards for anyone.
func TestConcurrentUse(t *testing.T) {
	ctx := start(t)
	var fired, expected atomic.Int64
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			seen := clock.Now()
			for range 100 {
				release := clock.Hold()
				set := clock.Now()
				delay := time.Duration(rand.IntN(90)-10) * time.Minute
				timer := clock.NewTimer(delay)
				release()
				if rand.IntN(4) == 0 {
					timer.Reset(delay)
					set = seen // It may have moved before Reset.
				}
				if rand.IntN(4) == 0 {
					timer.Stop()
					continue
				}
				expected.Add(1)
				at := <-timer.C
				if at.Before(set.Add(delay)) || at.Before(seen) || !clock.Now().Equal(at) {
					t.Errorf("set at %s for %s, fired at %s, now %s", set, delay, at, clock.Now())
				}
				seen = at
				fired.Add(1)
				timer.Stop()
			}
		})
	}
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	var movers sync.WaitGroup
	for range 3 {
		movers.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				// Another mover may have passed this time already.
				_ = clock.Advance(ctx, clock.Now().Add(30*time.Minute), nil)
				if ctx.Err() != nil {
					t.Error("stuck")
					return
				}
			}
		})
	}
	movers.Wait()
	if fired.Load() != expected.Load() {
		t.Fatalf("%d of %d timers fired", fired.Load(), expected.Load())
	}
}

// Whoever moved the clock learns what kept it, not only that it took too long.
func TestAJumpThatTakesTooLongSaysWhy(t *testing.T) {
	ctx := start(t)
	release := clock.Hold()
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	err := clock.Advance(short, day.Add(time.Hour), nil)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "clock_test.TestAJumpThatTakesTooLongSaysWhy") {
		t.Fatalf("held: %v", err)
	}
	release()

	stop := make(chan struct{})
	done := everySecond(stop)
	defer func() { close(stop); <-done }()
	short, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	err = clock.Advance(short, day.AddDate(1000, 0, 0), nil)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timers fired on the way") || !strings.Contains(err.Error(), "clock_test.everySecond") {
		t.Fatalf("crawling: %v", err)
	}
}

func everySecond(stop chan struct{}) (done chan struct{}) {
	done = make(chan struct{})
	timer := clock.NewTimer(time.Second)
	go func() {
		defer close(done)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-timer.C:
				timer.Reset(time.Second)
			}
		}
	}()
	return done
}
