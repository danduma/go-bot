package proactive

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type failingStorage struct {
	memoryStorage
	full atomic.Bool
}

func (f *failingStorage) Save(state State) error {
	if f.full.Load() {
		return errors.New("no space left")
	}
	return f.memoryStorage.Save(state)
}

func TestDriverSurvivesAFailedStateWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		storage := &failingStorage{}
		hooks := testHooks()
		var runs atomic.Int32
		execute := hooks.Execute
		hooks.Execute = func(ctx context.Context, state State, reason WakeReason) (Completed, error) {
			runs.Add(1)
			return execute(ctx, state, reason)
		}
		service, err := NewService(storage, hooks)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Configure(true, mainID); err != nil {
			t.Fatal(err)
		}
		storage.full.Store(true)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- service.Run(ctx) }()
		time.Sleep(5 * time.Minute)
		if runs.Load() != 0 {
			t.Fatalf("ran %d times without saved state", runs.Load())
		}
		storage.full.Store(false)
		time.Sleep(time.Minute)
		if runs.Load() != 1 {
			t.Fatalf("runs after storage recovered: %d", runs.Load())
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// failOnceStorage recovers right after the first failed write.
type failOnceStorage struct {
	memoryStorage
	fail atomic.Bool
}

func (f *failOnceStorage) Save(state State) error {
	if f.fail.CompareAndSwap(true, false) {
		return errors.New("no space left")
	}
	return f.memoryStorage.Save(state)
}

func TestDriverRetriesWhenStorageRecoversImmediately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		storage := &failOnceStorage{}
		hooks := testHooks()
		var runs atomic.Int32
		execute := hooks.Execute
		hooks.Execute = func(ctx context.Context, state State, reason WakeReason) (Completed, error) {
			runs.Add(1)
			return execute(ctx, state, reason)
		}
		service, err := NewService(storage, hooks)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Configure(true, mainID); err != nil {
			t.Fatal(err)
		}
		storage.fail.Store(true)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- service.Run(ctx) }()
		time.Sleep(time.Minute)
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if runs.Load() != 1 {
			t.Fatalf("runs after storage recovered: %d", runs.Load())
		}
	})
}
