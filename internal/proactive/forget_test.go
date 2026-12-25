package proactive

import (
	"context"
	"errors"
	"testing"
	"time"

	"kami/harness/memory"
)

func TestForgettingAPurposeWhileItsWorkRuns(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	store := &memoryStorage{}
	service, err := NewService(store, testHooks())
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return now }
	if err := service.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	for id, purpose := range map[string]string{"due": "Write the feed. Mention Rua Augusta 7.", "only": "Check Rua Augusta 7", "other": "Water the plants"} {
		at := now.Add(time.Hour)
		if id != "due" {
			at = now.Add(5 * time.Hour)
		}
		if _, err := service.ManageProgress("create", id, at.Format(time.RFC3339), purpose); err != nil {
			t.Fatal(err)
		}
	}
	phrases, err := memory.NewPhrases([]string{"Rua Augusta 7"})
	if err != nil {
		t.Fatal(err)
	}
	cuts := service.PreviewForget(phrases)
	if len(cuts) != 2 || len(service.Snapshot().Progress) != 3 {
		t.Fatalf("%+v", cuts)
	}
	if _, err := service.ForgetApproved(phrases, cuts[:1]); !errors.Is(err, memory.ErrChanged) || len(service.Snapshot().Progress) != 3 {
		t.Fatal("removed what the owner did not see", err)
	}
	now = now.Add(2 * time.Hour)
	service.hooks.Execute = func(context.Context, State, WakeReason) (Completed, error) {
		if gone, err := service.ForgetApproved(phrases, cuts); err != nil || len(gone) != 2 {
			t.Error(gone, err)
		}
		state := service.Snapshot()
		if len(state.Progress) != 2 || state.Progress[0].Purpose != "Write the feed." || len(state.ActiveProgress) != 1 || state.ActiveProgress[0] != state.Progress[0] {
			t.Errorf("%+v", state)
		}
		return Completed{Turn: 1, CompletedAt: now.UnixMilli()}, nil
	}
	if err := service.runOnce(t.Context(), ProgressWake); err != nil {
		t.Fatal(err)
	}
	// The due work is over although its text changed on the way.
	if state := service.Snapshot(); len(state.Progress) != 1 || state.Progress[0].ID != "other" {
		t.Fatalf("%+v", state.Progress)
	}
}
