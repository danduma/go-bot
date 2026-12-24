//go:build sim

package proactive

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"kami/harness/clock"
)

func TestJumpRunsBackgroundWorkAtItsOwnTime(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var service *Service
	var runs []string
	arrange := func(id string, at time.Time) {
		if _, err := service.ManageProgress("create", id, at.Format(time.RFC3339), "Continue"); err != nil {
			t.Error(err)
		}
	}
	hooks := testHooks()
	hooks.Execute = func(_ context.Context, state State, reason WakeReason) (Completed, error) {
		runs = append(runs, string(reason)+" "+clock.Now().UTC().Format("02 15:04"))
		switch len(runs) {
		case 1:
			arrange("evening", start.Add(12*time.Hour))
			arrange("noon", start.Add(4*time.Hour))
		case 2:
			arrange("afternoon", start.Add(7*time.Hour))
		}
		return Completed{Turn: state.CompletedTurn + 1, CompletedAt: clock.Now().UnixMilli()}, nil
	}
	service, err := NewService(FileStorage{Path: filepath.Join(t.TempDir(), "proactive.json")}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- service.Run(ctx) }()
	if err := clock.Advance(ctx, start.Add(24*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	want := []string{
		string(InitialWake) + " 04 08:00", string(ProgressWake) + " 04 12:00",
		string(ProgressWake) + " 04 15:00", string(ProgressWake) + " 04 20:00",
	}
	if !slices.Equal(runs, want) {
		t.Fatalf("ran %q, want %q", runs, want)
	}
	if state := service.Snapshot(); state.LastRunStartedAt != start.Add(12*time.Hour).UnixMilli() {
		t.Fatalf("last run is stamped %s", time.UnixMilli(state.LastRunStartedAt).UTC())
	}

	// News is dealt with when it has settled, although the jump follows at once.
	if err := service.Changed(); err != nil {
		t.Fatal(err)
	}
	if err := clock.Advance(ctx, start.Add(48*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	settled := start.Add(24 * time.Hour).Add(StabilityWindow).Format("02 15:04")
	if len(runs) != 5 || runs[4] != string(ChangeWake)+" "+settled {
		t.Fatalf("ran %q, want a change at %s", runs, settled)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
