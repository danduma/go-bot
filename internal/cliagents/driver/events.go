package driver

import "sync"

// Events is the queue between a driver and its session. Adding never waits, so
// the goroutine that reads the CLI never stops reading.
type Events struct {
	mu      sync.Mutex
	waiting []Event
	closed  bool
	wake    chan struct{}
	out     chan Event
	quit    chan struct{}
	once    sync.Once
}

func NewEvents() *Events {
	e := &Events{wake: make(chan struct{}, 1), out: make(chan Event), quit: make(chan struct{})}
	go e.pass()
	return e
}

// Add queues an event. After Close it does nothing.
func (e *Events) Add(event Event) {
	e.mu.Lock()
	if !e.closed {
		e.waiting = append(e.waiting, event)
	}
	e.mu.Unlock()
	e.nudge()
}

// Close lets the reader take what is queued and then closes its channel.
func (e *Events) Close() {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.nudge()
}

// Drop is Close for a reader that has gone.
func (e *Events) Drop() {
	e.Close()
	e.once.Do(func() { close(e.quit) })
}

func (e *Events) Out() <-chan Event { return e.out }

func (e *Events) nudge() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Events) pass() {
	defer close(e.out)
	for {
		e.mu.Lock()
		batch, closed := e.waiting, e.closed
		e.waiting = nil
		e.mu.Unlock()
		for _, event := range batch {
			select {
			case e.out <- event:
			case <-e.quit:
				return
			}
		}
		if len(batch) > 0 {
			continue
		}
		if closed {
			return
		}
		select {
		case <-e.wake:
		case <-e.quit:
			return
		}
	}
}
