//go:build sim

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"kami/harness/clock"
	"kami/internal/localstate"
)

// failureList is what went wrong and the driver has not been told yet. Kami
// goes on after a failure, which would falsify whatever is measured afterwards.
// The list is in the state folder, so a stop in between does not hide anything.
//
// Nothing takes a failure back: harness/failure reports only what no further
// attempt has repaired, and a later success is another piece of work.
type failureList struct {
	path string

	mu       sync.Mutex
	untold   []string
	stopping func() bool // A stop breaks off work, which is no failure.
}

func openFailureList(path string) (*failureList, error) {
	l := &failureList{path: path, stopping: func() bool { return false }}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &l.untold)
	}
	if err != nil {
		return nil, fmt.Errorf("read the failures of this simulation: %w", err)
	}
	return l, nil
}

// until makes the list end with the Host: ctx is done when it is told to stop.
func (l *failureList) until(ctx context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stopping = func() bool { return ctx.Err() != nil }
}

func (l *failureList) add(text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopping() {
		return
	}
	l.untold = append(l.untold, clock.Now().UTC().Format(time.RFC3339)+": "+text)
	if err := l.save(); err != nil {
		l.untold = append(l.untold, err.Error())
	}
}

// tell returns each failure once.
func (l *failureList) tell() ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	untold := l.untold
	if len(untold) == 0 {
		return nil, nil
	}
	l.untold = nil
	return untold, l.save()
}

func (l *failureList) save() error {
	raw, err := json.Marshal(l.untold)
	if err == nil {
		err = localstate.WritePrivate(l.path, raw)
	}
	if err != nil {
		return fmt.Errorf("save the failures of this simulation: %w", err)
	}
	return nil
}
