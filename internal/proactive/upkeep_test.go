package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// Synthetic time starts at midnight UTC.
func TestUpkeepRunsOnceADayAndOnlyWhenNotesChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex // Sleeping does not order what the goroutines share.
		var runs []string
		asked, changed := 0, false
		var fail error
		hooks := testHooks()
		hooks.Zone = time.UTC
		hooks.Upkeep = func(context.Context) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			asked++
			return changed, nil
		}
		hooks.Execute = func(_ context.Context, state State, reason WakeReason) (Completed, error) {
			mu.Lock()
			defer mu.Unlock()
			runs = append(runs, string(reason)+" "+time.Now().UTC().Format("02 15:04"))
			if reason == UpkeepWake {
				if fail != nil {
					return Completed{}, fail
				}
				changed = false
			}
			return Completed{Turn: state.CompletedTurn + 1, CompletedAt: time.Now().UnixMilli(), Upkeep: reason == UpkeepWake}, nil
		}
		storage := &memoryStorage{}
		start := func() (*Service, func()) {
			service, err := NewService(storage, hooks)
			if err != nil {
				t.Fatal(err)
			}
			if err := service.Configure(true, mainID); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- service.Run(ctx) }()
			return service, func() {
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
		}
		check := func(asks int, want ...string) {
			t.Helper()
			synctest.Wait()
			mu.Lock()
			defer mu.Unlock()
			if asked != asks || !slices.Equal(runs, want) {
				t.Fatalf("asked %d times and ran %q, want %d and %q", asked, runs, asks, want)
			}
			runs, asked = nil, 0
		}
		set := func(needed bool, err error) {
			mu.Lock()
			defer mu.Unlock()
			changed, fail = needed, err
		}
		service, stop := start()
		check(0, "initial 01 00:00")
		time.Sleep(10 * 24 * time.Hour)
		check(10) // Ten days without a change, and no run.
		set(true, nil)
		time.Sleep(24 * time.Hour)
		check(1, "memory-upkeep 11 04:00")
		time.Sleep(24 * time.Hour)
		check(1)

		set(true, errors.New("the model is away"))
		time.Sleep(48 * time.Hour)
		check(2, "memory-upkeep 13 04:00", "memory-upkeep 14 04:00") // Not again and again.
		if service.Status().Error == "" {
			t.Fatal("the failure is not shown")
		}
		set(true, nil)
		stop()

		// A Host that was off makes up for it once.
		time.Sleep(5 * 24 * time.Hour)
		_, stop = start()
		time.Sleep(time.Hour)
		check(1, "recovery 20 00:00", "memory-upkeep 20 00:00")
		stop()
	})
}

func TestUpkeepTakesNoOtherMessageAndIsRepeatedIfOneWasWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var runs []WakeReason
		accepted := 0
		waiting := true
		hooks := testHooks()
		hooks.Zone = time.UTC
		hooks.Upkeep = func(context.Context) (bool, error) { return true, nil }
		hooks.AcceptPlugin = func(context.Context, State, PluginEvent) error { accepted++; return nil }
		hooks.Execute = func(_ context.Context, state State, reason WakeReason) (Completed, error) {
			runs = append(runs, reason)
			own := reason == UpkeepWake && !waiting
			waiting = waiting && reason != UpkeepWake
			return Completed{Turn: state.CompletedTurn + 1, CompletedAt: time.Now().UnixMilli(), Upkeep: own}, nil
		}
		service, err := NewService(&memoryStorage{}, hooks)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Configure(true, mainID); err != nil {
			t.Fatal(err)
		}
		offered := false
		service.hooks.Prepare = func(context.Context, State) error {
			if len(runs) == 1 && !offered { // While the upkeep begins.
				offered = true
				_, err := service.Notify(PluginEvent{EventInput: EventInput{Type: "x", Data: json.RawMessage(`{}`)}, Source: PluginSource{Kind: "plugin", PluginID: "p", InstanceID: "i"}})
				return err
			}
			return nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- service.Run(ctx) }()
		time.Sleep(5 * time.Hour)
		synctest.Wait()
		if want := []WakeReason{InitialWake, UpkeepWake, PluginWake, UpkeepWake}; !slices.Equal(runs, want) || accepted != 1 {
			t.Fatalf("ran %q with %d events, want %q", runs, accepted, want)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// The upkeep is no run for other work, so that work neither waits longer nor is done by it.
func TestUpkeepLeavesOtherWorkAsItWas(t *testing.T) {
	for name, upkeepFails := range map[string]bool{"done": false, "failed": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var runs []string
				hooks := testHooks()
				hooks.Zone = time.UTC
				hooks.Upkeep = func(context.Context) (bool, error) { return true, nil }
				hooks.Execute = func(_ context.Context, state State, reason WakeReason) (Completed, error) {
					mu.Lock()
					defer mu.Unlock()
					runs = append(runs, string(reason)+" "+time.Now().UTC().Format("15:04"))
					if reason == UpkeepWake && len(state.ActiveProgress) != 0 {
						t.Errorf("the upkeep was given %+v", state.ActiveProgress)
					}
					if len(runs) == 2 || reason == UpkeepWake && upkeepFails {
						return Completed{}, errors.New("the model is away")
					}
					return Completed{Turn: state.CompletedTurn + 1, CompletedAt: time.Now().UnixMilli(), Upkeep: reason == UpkeepWake}, nil
				}
				service, err := NewService(&memoryStorage{}, hooks)
				if err != nil {
					t.Fatal(err)
				}
				if err := service.Configure(true, mainID); err != nil {
					t.Fatal(err)
				}
				if _, err := service.ManageProgress("create", "flight", time.Now().Add(time.Hour).Format(time.RFC3339), "Book the flight"); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- service.Run(ctx) }()
				time.Sleep(3*time.Hour + 55*time.Minute)
				if err := service.Changed(); err != nil {
					t.Fatal(err)
				}
				time.Sleep(6 * time.Minute)
				synctest.Wait()
				want := []string{"initial 00:00", "scheduled-progress 01:00", "memory-upkeep 04:00"}
				if upkeepFails {
					if state := service.Snapshot(); !state.PendingChange || len(state.Progress) != 1 {
						t.Errorf("after the upkeep: %+v", state)
					}
					want = append(want, "information-changed 04:05")
				} else {
					// The model is back, so the flight is next, and this run sees the change too.
					want = append(want, "scheduled-progress 04:00")
				}
				time.Sleep(time.Hour)
				synctest.Wait()
				mu.Lock()
				defer mu.Unlock()
				if !slices.Equal(runs, want) {
					t.Errorf("ran %q, want %q", runs, want)
				}
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestAChangeBeforeTheUpkeepHasItsRunInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var runs []string
		hooks := testHooks()
		hooks.Zone = time.UTC
		hooks.Upkeep = func(context.Context) (bool, error) { return true, nil }
		hooks.Execute = func(_ context.Context, state State, reason WakeReason) (Completed, error) {
			runs = append(runs, string(reason)+" "+time.Now().UTC().Format("15:04"))
			return Completed{Turn: state.CompletedTurn + 1, CompletedAt: time.Now().UnixMilli(), Upkeep: reason == UpkeepWake}, nil
		}
		service, err := NewService(&memoryStorage{}, hooks)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Configure(true, mainID); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- service.Run(ctx) }()
		time.Sleep(3*time.Hour + 55*time.Minute)
		if err := service.Changed(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if want := []string{"initial 00:00", "memory-upkeep 04:00", "information-changed 04:05"}; !slices.Equal(runs, want) {
			t.Errorf("ran %q, want %q", runs, want)
		}
	})
}

// After a restart an ordinary run can take the message of an upkeep that was interrupted.
func TestARunThatTookTheUpkeepsMessageLeavesItsOwnWork(t *testing.T) {
	now := time.Date(2026, 12, 5, 4, 10, 0, 0, time.UTC)
	service, err := NewService(&memoryStorage{}, testHooks())
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return now }
	if err := service.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ManageProgress("create", "flight", now.Add(time.Minute).Format(time.RFC3339), "Book the flight"); err != nil {
		t.Fatal(err)
	}
	if err := service.Changed(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	service.hooks.Execute = func(context.Context, State, WakeReason) (Completed, error) {
		return Completed{Turn: 1, CompletedAt: now.UnixMilli(), Upkeep: true}, nil
	}
	if err := service.runOnce(t.Context(), RecoverWake); err != nil {
		t.Fatal(err)
	}
	if state := service.Snapshot(); len(state.Progress) != 1 || !state.PendingChange {
		t.Fatalf("the upkeep took other work with it: %+v", state)
	}
}
