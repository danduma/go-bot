//go:build sim

// Package clock is where Kami gets the time for dates, stamps and schedules.
// This build can simulate it. The clock is real until Start; from then on it
// moves only in Advance, which gives every timer its turn at its own time.
package clock

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// simulated is nil while the clock is real.
var simulated atomic.Pointer[simulation]

type simulation struct {
	moving chan struct{} // holds one item while an Advance runs

	mu     sync.Mutex
	now    time.Time
	timers []*Timer      // waiting; by time, then in the order they were set
	busy   int           // holds, and fired timers whose work is not done
	begun  uint64        // how often work has begun
	quiet  chan struct{} // closed when busy returns to zero
}

// Start sets the clock to t and stops it there. Call it before anything that
// uses the clock: a timer that exists already stays on real time. stop returns
// to real time for the next test; timers that still wait then never fire.
func Start(t time.Time) (stop func()) {
	s := &simulation{moving: make(chan struct{}, 1), now: t.Round(0).Local()}
	if !simulated.CompareAndSwap(nil, s) {
		panic("clock: already started")
	}
	return func() { simulated.CompareAndSwap(s, nil) }
}

// Advance moves the clock forward to t. It stops at the time of each timer on
// the way, fires that one timer and goes on when its work and all holds are
// done. Timers set on the way are included.
//
// Work often continues where the clock cannot see it, such as in an Agent's
// turn. settle waits for that. Advance calls it before every move, and again if
// more work began meanwhile. It may be nil.
//
// After an error the clock stays at the time it reached.
func Advance(ctx context.Context, t time.Time, settle func(context.Context) error) error {
	s := simulated.Load()
	if s == nil {
		return errors.New("the clock is real; it cannot be moved")
	}
	select {
	case s.moving <- struct{}{}:
		defer func() { <-s.moving }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if now := s.time(); t.Before(now) {
		return fmt.Errorf("the clock cannot go back from %s to %s", now.Format(time.RFC3339Nano), t.Format(time.RFC3339Nano))
	}
	t = t.Round(0).Local()
	for {
		begun, err := s.finished(ctx)
		if err != nil {
			return err
		}
		if settle != nil {
			if err := settle(ctx); err != nil {
				return err
			}
		}
		if s.move(t, begun) {
			return nil
		}
	}
}

// Now returns the current time.
func Now() time.Time {
	if s := simulated.Load(); s != nil {
		return s.time()
	}
	return time.Now()
}

// Hold keeps simulated time still until release is called. A goroutine that
// hands work to another one uses it, so time cannot move on in between.
func Hold() (release func()) {
	s := simulated.Load()
	if s == nil {
		return func() {}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.begin()
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.end()
	})
}

func (s *simulation) time() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

// finished waits until nothing holds the clock and returns begun at that time.
func (s *simulation) finished(ctx context.Context) (uint64, error) {
	for {
		s.mu.Lock()
		busy, begun, quiet := s.busy, s.begun, s.quiet
		s.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if busy == 0 {
			return begun, nil
		}
		select {
		case <-ctx.Done():
		case <-quiet:
		}
	}
}

// move goes to the next timer, or to t if none is left before it. It does
// nothing if work began since begun was read.
func (s *simulation) move(t time.Time, begun uint64) (arrived bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.begun != begun {
		return false
	}
	if len(s.timers) == 0 || s.timers[0].at.After(t) {
		s.now = t
		return true
	}
	next := s.timers[0]
	s.timers = slices.Delete(s.timers, 0, 1)
	s.now = next.at
	next.fire()
	return false
}

// begin and end are called with mu held.
func (s *simulation) begin() {
	if s.busy == 0 {
		s.quiet = make(chan struct{})
	}
	s.busy++
	s.begun++
}

func (s *simulation) end() {
	if s.busy--; s.busy == 0 {
		close(s.quiet)
	}
}

// Timer works like a [time.Timer]. The owner calls Stop or Reset when the work
// that a firing started is done, because simulated time stands still until then.
type Timer struct {
	C <-chan time.Time

	real *time.Timer // set if the clock was real when the timer was made

	// The rest belongs to a simulated timer and is guarded by clock.mu.
	clock   *simulation
	send    chan time.Time
	at      time.Time
	working bool // it fired, and neither Stop nor Reset was called since
}

// NewTimer returns a timer that sends the time on its channel after d. Zero or
// less fires at once, also when nothing moves the clock.
func NewTimer(d time.Duration) *Timer {
	s := simulated.Load()
	if s == nil {
		real := time.NewTimer(d)
		return &Timer{C: real.C, real: real}
	}
	send := make(chan time.Time, 1)
	t := &Timer{C: send, clock: s, send: send}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.set(d)
	return t
}

// Stop reports whether it kept the timer from firing. As with a [time.Timer],
// nothing can be received from C after it returns.
func (t *Timer) Stop() bool {
	if t.real != nil {
		return t.real.Stop()
	}
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	return t.clear()
}

// Reset sets the timer to fire after d and reports what Stop would have.
func (t *Timer) Reset(d time.Duration) bool {
	if t.real != nil {
		return t.real.Reset(d)
	}
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	active := t.clear()
	t.set(d)
	return active
}

func (t *Timer) set(d time.Duration) {
	s := t.clock
	if d <= 0 {
		t.fire()
		return
	}
	t.at = s.now.Add(d)
	place := slices.IndexFunc(s.timers, func(other *Timer) bool { return other.at.After(t.at) })
	if place < 0 {
		place = len(s.timers)
	}
	s.timers = slices.Insert(s.timers, place, t)
}

func (t *Timer) fire() {
	t.working = true
	t.clock.begin()
	t.send <- t.clock.now // Never blocks: clear emptied it.
}

func (t *Timer) clear() (active bool) {
	s := t.clock
	if place := slices.Index(s.timers, t); place >= 0 {
		s.timers = slices.Delete(s.timers, place, place+1)
		active = true
	}
	select {
	case <-t.send:
		active = true
	default:
	}
	if t.working {
		t.working = false
		s.end()
	}
	return active
}
