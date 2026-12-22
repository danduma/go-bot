package schedule

import (
	"context"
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
