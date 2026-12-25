package clifixture

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
)

// Listener reads the events of a session, as the engine does, and keeps them.
type Listener struct {
	t       testing.TB
	mu      sync.Mutex
	events  []driver.Event
	taken   int
	arrived chan struct{}
	closed  bool
}

func Listen(t testing.TB, conn driver.Conn) *Listener {
	l := &Listener{t: t, arrived: make(chan struct{}, 1)}
	go func() {
		for event := range conn.Events() {
			l.mu.Lock()
			l.events = append(l.events, event)
			l.mu.Unlock()
			l.nudge()
		}
		l.mu.Lock()
		l.closed = true
		l.mu.Unlock()
		l.nudge()
	}()
	return l
}

func (l *Listener) nudge() {
	select {
	case l.arrived <- struct{}{}:
	default:
	}
}

const patience = 30 * time.Second

// Until returns the next event of a kind and passes over those before it.
func (l *Listener) Until(kind driver.Kind) driver.Event {
	l.t.Helper()
	return l.Find(string(kind), func(e driver.Event) bool { return e.Kind == kind })
}

// Find returns the next event that is wanted and passes over those before it.
func (l *Listener) Find(what string, wanted func(driver.Event) bool) driver.Event {
	l.t.Helper()
	late := time.After(patience)
	for {
		l.mu.Lock()
		for l.taken < len(l.events) {
			event := l.events[l.taken]
			l.taken++
			if wanted(event) {
				l.mu.Unlock()
				return event
			}
		}
		closed := l.closed
		l.mu.Unlock()
		if closed {
			l.t.Fatalf("the events ended before %s:\n%s", what, l)
		}
		select {
		case <-l.arrived:
		case <-late:
			l.t.Fatalf("no %s came:\n%s", what, l)
		}
	}
}

// Rest waits for the end and returns all events from the first one on.
func (l *Listener) Rest() []driver.Event {
	l.t.Helper()
	late := time.After(patience)
	for {
		events, closed := l.So()
		if closed {
			return events
		}
		select {
		case <-l.arrived:
		case <-late:
			l.t.Fatalf("the events do not end:\n%s", l)
		}
	}
}

// So returns the events so far, and whether they have ended.
func (l *Listener) So() ([]driver.Event, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]driver.Event{}, l.events...), l.closed
}

func (l *Listener) String() string {
	events, _ := l.So()
	return Describe(events)
}

// Describe writes events in lines, without the pieces of text.
func Describe(events []driver.Event) string {
	var out strings.Builder
	for _, e := range events {
		if e.Kind == driver.Text {
			continue
		}
		fmt.Fprintf(&out, "%s", e.Kind)
		for name, value := range map[string]string{"turn": e.TurnID, "message": e.MessageID, "tool": e.ToolID, "label": e.Label, "outcome": string(e.Outcome), "text": e.Text} {
			if value != "" {
				fmt.Fprintf(&out, " %s=%.200q", name, value)
			}
		}
		if e.Kind == driver.Background {
			fmt.Fprintf(&out, " running=%d", e.Running)
		}
		if e.Failure != nil {
			fmt.Fprintf(&out, " failure=%s: %.300q", e.Failure.Code, e.Failure.Message)
		}
		if e.Usage != nil {
			fmt.Fprintf(&out, " %+v", *e.Usage)
		}
		if e.Quota != nil {
			fmt.Fprintf(&out, " %+v", *e.Quota)
		}
		out.WriteByte('\n')
	}
	return out.String()
}
