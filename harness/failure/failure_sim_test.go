//go:build sim

package failure

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestOnlyWhatNobodyWantedIsAFailure(t *testing.T) {
	var got []string
	receive := func(text string) { got = append(got, text) }
	Receiver.Store(&receive)
	t.Cleanup(func() { Receiver.Store(nil) })
	broken := errors.New("broken")

	Report(t.Context(), nil, "a turn")
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	Report(stopped, broken, "a stopped turn")
	byOwner, cancelCause := context.WithCancelCause(t.Context())
	cancelCause(errors.New("the owner canceled it"))
	Report(byOwner, broken, "a canceled turn")
	if len(got) != 0 {
		t.Fatalf("%q", got)
	}

	Report(t.Context(), broken, "the title of chat %s", "one")
	late, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	Report(late, late.Err(), "a late turn")
	// The turn's own cancel is derived from the time limit of whoever runs it.
	inner, cancelCause := context.WithCancelCause(late)
	cancelCause(nil)
	Report(inner, inner.Err(), "an inner one")
	want := []string{"the title of chat one failed: broken", "a late turn failed: context deadline exceeded", "an inner one failed: context deadline exceeded"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}
