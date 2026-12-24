package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestProgressMultipleArrangementsPersistAcrossFailureAndRetireIndependently(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	store := &memoryStorage{}
	hooks := testHooks()
	service, err := NewService(store, hooks)
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return now }
	if err := service.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	first := now.Add(time.Hour).Format(time.RFC3339)
	second := now.Add(2 * time.Hour).Format(time.RFC3339)
	if _, err := service.ManageProgress("create", "first", first, "Update the App from new information"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ManageProgress("create", "second", second, "Continue another investigation"); err != nil {
		t.Fatal(err)
	}
	// A later model/tool failure must not roll back an accepted arrangement.
	service.hooks.Execute = func(context.Context, State, WakeReason) (Completed, error) {
		return Completed{}, errors.New("model failed")
	}
	if err := service.runOnce(t.Context(), InitialWake); err == nil {
		t.Fatal("expected failure")
	}
	restored, err := NewService(store, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Snapshot().Progress) != 2 {
		t.Fatal("lost accepted progress")
	}
	now = now.Add(time.Hour)
	service.hooks.Execute = func(_ context.Context, state State, _ WakeReason) (Completed, error) {
		if len(state.ActiveProgress) != 1 || state.ActiveProgress[0].ID != "first" {
			t.Fatalf("due: %+v", state.ActiveProgress)
		}
		// Reschedule the due item and add another while this turn is running.
		if _, err := service.ManageProgress("update", "first", now.Add(3*time.Hour).Format(time.RFC3339), "Finish updating the App"); err != nil {
			t.Fatal(err)
		}
		if _, err := service.ManageProgress("create", "third", now.Add(4*time.Hour).Format(time.RFC3339), "Other work"); err != nil {
			t.Fatal(err)
		}
		return Completed{Turn: 1, CompletedAt: now.UnixMilli()}, nil
	}
	if err := service.runOnce(t.Context(), ProgressWake); err != nil {
		t.Fatal(err)
	}
	if len(service.Snapshot().Progress) != 3 {
		t.Fatal("completion overwrote changed arrangements")
	}
	now = now.Add(time.Hour)
	service.hooks.Execute = func(context.Context, State, WakeReason) (Completed, error) {
		return Completed{Turn: 2, CompletedAt: now.UnixMilli()}, nil
	}
	if err := service.runOnce(t.Context(), ProgressWake); err != nil {
		t.Fatal(err)
	}
	if state := service.Snapshot(); len(state.Progress) != 2 || state.Progress[0].ID != "first" {
		t.Fatalf("wrong arrangements retired: %+v", state.Progress)
	}
	if _, err := service.ManageProgress("cancel", "first", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ManageProgress("cancel", "third", "", ""); err != nil {
		t.Fatal(err)
	}
	if at, _ := service.Snapshot().NextWake(); !at.IsZero() {
		t.Fatalf("cancelled work still wakes at %s", at)
	}
}

func TestOrdinaryCompletionWithoutProgressWaitsForEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hooks := testHooks()
		calls := 0
		hooks.Execute = func(context.Context, State, WakeReason) (Completed, error) {
			calls++
			return Completed{Turn: uint64(calls), CompletedAt: time.Now().UnixMilli()}, nil
		}
		s, err := NewService(&memoryStorage{}, hooks)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()
		if err := s.Configure(true, mainID); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if calls != 1 || s.Status().Phase != "waiting" {
			t.Fatalf("spinning without progress: calls=%d status=%+v", calls, s.Status())
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestLegacyTimerMigratesOnceAndCompletionRecoveryRetiresDueWork(t *testing.T) {
	now := time.Now()
	store := &memoryStorage{}
	old := State{SessionID: mainID, MainSessionID: mainID, NextCheck: &LegacyCheck{At: now.Add(-time.Hour).Format(time.RFC3339), Reason: "Continue existing work"}, LastRunStartedAt: now.Add(-time.Minute).UnixMilli()}
	if err := store.Save(old); err != nil {
		t.Fatal(err)
	}
	s, err := NewService(store, testHooks())
	if err != nil {
		t.Fatal(err)
	}
	state := s.Snapshot()
	if state.NextCheck != nil || len(state.Progress) != 1 || state.Progress[0].Purpose != old.NextCheck.Reason {
		t.Fatalf("migration: %+v", state)
	}
	state.ActiveProgress = append([]Progress(nil), state.Progress...)
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	s, err = NewService(store, testHooks())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.apply(Completed{Turn: 1, CompletedAt: now.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	s, err = NewService(store, testHooks())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Snapshot().Progress) != 0 {
		t.Fatal("restart recreated retired legacy work")
	}
}

func TestSendToMainUsesExistingDeliveryAndReturnsFailureToAgent(t *testing.T) {
	hooks := testHooks()
	fail := true
	var ids []string
	hooks.DeliverMessage = func(_ context.Context, state State, m Message) error {
		if state.MainSessionID != mainID {
			t.Fatal("wrong target")
		}
		ids = append(ids, m.ID)
		if fail {
			return errors.New("main unavailable")
		}
		return nil
	}
	s, err := NewService(&memoryStorage{}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendToMain(t.Context(), "stable-id", "Useful finding"); err == nil {
		t.Fatal("delivery failure hidden")
	}
	fail = false
	if _, err := s.SendToMain(t.Context(), "stable-id", "Useful finding"); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != ids[1] {
		t.Fatal("delivery identity changed")
	}
	raw, _ := json.Marshal(s.Snapshot())
	if string(raw) == "" || json.Valid(raw) == false {
		t.Fatal("invalid state")
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	if _, ok := fields["outbox"]; ok {
		t.Fatal("manufactured a separate message store")
	}
}

func TestProgressToolCanCorrectInvalidTimeAndDoesNotExposeOtherTools(t *testing.T) {
	s, err := NewService(&memoryStorage{}, testHooks())
	if err != nil {
		t.Fatal(err)
	}
	tools := s.Tools()
	for _, raw := range []string{`{"operation":"create","at":"yesterday","purpose":"Work"}`, `{"operation":"create","at":"2099-01-01T00:00:00","purpose":"Work"}`, `{"operation":"update","id":"missing","purpose":"Work"}`} {
		if _, err := tools[0].Execute(t.Context(), json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, err := tools[0].Execute(t.Context(), json.RawMessage(`{"operation":"create","at":"2099-01-01T00:00:00Z","purpose":"Maintain the app"}`)); err != nil {
		t.Fatal(err)
	}
	if len(s.Snapshot().Progress) != 1 {
		t.Fatal("correction failed")
	}
}
