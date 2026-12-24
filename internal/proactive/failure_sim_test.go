//go:build sim

package proactive

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/harness/failure"
)

func TestAFailedRunIsReportedAndOneThatTheOwnerStoppedIsNot(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	var got atomic.Pointer[string]
	receive := func(text string) { got.Store(&text) }
	failure.Receiver.Store(&receive)
	t.Cleanup(func() { failure.Receiver.Store(nil) })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	problem, working := context.DeadlineExceeded, make(chan struct{}, 1)
	hooks := testHooks()
	hooks.Execute = func(ctx context.Context, _ State, _ WakeReason) (Completed, error) {
		if problem != nil {
			return Completed{}, problem
		}
		working <- struct{}{}
		<-ctx.Done()
		return Completed{}, errors.New("stopped in the middle")
	}
	service, err := NewService(FileStorage{Path: filepath.Join(t.TempDir(), "proactive.json")}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	go func() { _ = service.Run(ctx) }()
	settle := func(d time.Duration) {
		t.Helper()
		if err := clock.Advance(ctx, clock.Now().Add(d), nil); err != nil {
			t.Fatal(err)
		}
	}
	settle(time.Hour)
	if text := got.Swap(nil); text == nil || !strings.Contains(*text, "background work failed: context deadline exceeded") {
		t.Fatalf("at its time limit: %v", text)
	}
	problem = nil
	if err := service.Configure(false, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Configure(true, ""); err != nil {
		t.Fatal(err)
	}
	moved := make(chan error, 1)
	go func() { moved <- clock.Advance(ctx, clock.Now().Add(time.Hour), nil) }()
	<-working
	if err := service.Configure(false, ""); err != nil {
		t.Fatal(err)
	}
	if err := <-moved; err != nil {
		t.Fatal(err)
	}
	if text := got.Load(); text != nil {
		t.Fatalf("switched off: %q", *text)
	}
}
