package schedule

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type cancellingStore struct {
	Store
	cancel context.CancelFunc
}

func (s *cancellingStore) Save(ctx context.Context, document Document) error {
	if s.cancel != nil {
		s.cancel()
	}
	return s.Store.Save(ctx, document)
}

func TestCallerLeavingDuringASaveKeepsSchedulesRunning(t *testing.T) {
	store := &cancellingStore{Store: FileStore{Path: filepath.Join(t.TempDir(), "schedule.json")}}
	service, err := NewHostService(store, noOpHostPrepare, func(context.Context, string, string) (string, error) { return "m", nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	ctx, cancel := context.WithCancel(context.Background())
	store.cancel = cancel
	if _, err := service.CreateFor(ctx, "first", func(now time.Time) (Record, error) { return NewAfter("a", "A", "Check", 3600, now) }); err != nil {
		t.Fatalf("create: %v", err)
	}
	if tasks, err := service.ListFor("first"); err != nil || len(tasks) != 1 {
		t.Fatalf("schedules stopped: %+v %v", tasks, err)
	}
}

func TestSchedulesResumeWhenStorageRecovers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &memoryStore{document: Document{Version: 1}}
		var delivered []string // guarded by store.mu
		service, err := NewHostService(store, noOpHostPrepare, func(_ context.Context, _, text string) (string, error) {
			store.mu.Lock()
			delivered = append(delivered, text)
			store.failSave = len(delivered) == 1
			store.mu.Unlock()
			return "message", nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer service.Close()
		create := func(id string, seconds int64) {
			t.Helper()
			if _, err := service.CreateFor(context.Background(), "first", func(now time.Time) (Record, error) { return NewAfter(id, id, id, seconds, now) }); err != nil {
				t.Fatal(err)
			}
		}
		create("a", 1)
		create("b", 120)
		time.Sleep(45 * time.Second)
		if _, err := service.ListFor("first"); err == nil {
			t.Fatal("schedules look healthy while storage fails")
		}
		store.mu.Lock()
		store.failSave = false
		store.mu.Unlock()
		time.Sleep(2 * time.Minute)
		store.mu.Lock()
		defer store.mu.Unlock()
		if len(delivered) != 2 || !strings.Contains(delivered[1], `"b"`) {
			t.Fatalf("deliveries after recovery: %q", delivered)
		}
		task, found, err := service.LookupFor("first", "a")
		if err != nil || !found || task.LastDelivery == nil || task.LastDelivery.MessageID != "message" {
			t.Fatalf("receipt was lost: %+v %v %v", task, found, err)
		}
	})
}

func recoveryService(t *testing.T, store *memoryStore, deliver HostDeliver) (*Service, time.Time) {
	t.Helper()
	service, err := NewHostService(store, noOpHostPrepare, deliver)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return start }
	return service, start
}

func TestFailedBatchReceiptDoesNotRepeatTheGroup(t *testing.T) {
	ctx := context.Background()
	store := &memoryStore{document: Document{Version: 1}}
	deliveries := 0
	service, start := recoveryService(t, store, func(context.Context, string, string) (string, error) {
		deliveries++
		store.failSave = true
		return "batch", nil
	})
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	for _, id := range []string{"a", "b"} {
		if _, err := service.CreateFor(ctx, "first", func(time.Time) (Record, error) { return NewEvery(id, "Review", id, 60, start) }); err != nil {
			t.Fatal(err)
		}
	}
	service.mu.Lock()
	service.now = func() time.Time { return start.Add(61 * time.Second) }
	service.mu.Unlock()
	if failed := service.dispatchDue(ctx, nil); !failed["a"] || !failed["b"] || deliveries != 1 {
		t.Fatalf("failed=%v deliveries=%d", failed, deliveries)
	}
	store.failSave = false
	service.recoverSave(ctx)
	if failed := service.dispatchDue(ctx, nil); len(failed) != 0 || deliveries != 1 {
		t.Fatalf("after recovery: failed=%v deliveries=%d", failed, deliveries)
	}
	for _, id := range []string{"a", "b"} {
		task, found, err := service.LookupFor("first", id)
		if err != nil || !found || task.LastDelivery == nil || task.LastDelivery.MessageID != "batch" {
			t.Fatalf("receipt of %s was lost: %+v %v %v", id, task, found, err)
		}
	}
}

func TestFailedPreparationDoesNotRepeatAnotherReminder(t *testing.T) {
	ctx := context.Background()
	store := &memoryStore{document: Document{Version: 1}}
	delivered := map[string]int{}
	service, start := recoveryService(t, store, func(_ context.Context, session, _ string) (string, error) {
		delivered[session]++
		return "message", nil
	})
	created := 0
	service.SetSessionCreator(func(context.Context, string) error { created++; return nil })
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if _, err := service.CreateForTarget(ctx, "owner", &Target{Kind: "new"}, func(time.Time) (Record, error) { return NewAfter("new", "New", "Check", 60, start) }); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateFor(ctx, "first", func(time.Time) (Record, error) { return NewAfter("a", "A", "Check", 60, start) }); err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	service.now = func() time.Time { return start.Add(61 * time.Second) }
	service.mu.Unlock()
	store.failSave = true
	service.dispatchDue(ctx, nil)
	if len(delivered) != 0 {
		t.Fatalf("delivered without storage: %v", delivered)
	}
	store.failSave = false
	service.recoverSave(ctx)
	for range 2 {
		if failed := service.dispatchDue(ctx, nil); len(failed) != 0 {
			t.Fatalf("after recovery: %v", failed)
		}
	}
	if len(delivered) != 2 || delivered["first"] != 1 || created != 1 {
		t.Fatalf("deliveries: %v, Sessions created: %d", delivered, created)
	}
}

func TestFailedDeliveryIsTriedAgainOnItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &memoryStore{document: Document{Version: 1}}
		var attempts []time.Time // guarded by store.mu
		service, err := NewHostService(store, noOpHostPrepare, func(context.Context, string, string) (string, error) {
			store.mu.Lock()
			defer store.mu.Unlock()
			attempts = append(attempts, time.Now())
			if len(attempts) < 4 {
				return "", errors.New("the session is unavailable")
			}
			return "message", nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := service.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer service.Close()
		if _, err := service.CreateFor(context.Background(), "first", func(now time.Time) (Record, error) { return NewAfter("a", "A", "Check", 1, now) }); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		store.mu.Lock()
		defer store.mu.Unlock()
		if len(attempts) != 4 || attempts[1].Sub(attempts[0]) != 30*time.Second || attempts[3].Sub(attempts[2]) != 2*time.Minute {
			t.Fatalf("attempts: %v", attempts)
		}
	})
}
