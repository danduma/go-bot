package controller

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestAccountLocksAreIndependentAndCancellable(t *testing.T) {
	var locks accountLocks
	unlock, err := locks.lock(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range manyAccounts() {
		other, err := locks.lock(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		other()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := locks.lock(ctx, "alice"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("waiting could not be cancelled", err)
	}
	unlock()
	if again, err := locks.lock(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	} else {
		again()
	}
	if len(locks.held) != 0 {
		t.Fatal("unused locks were kept", len(locks.held))
	}
}

// More accounts than the former 64 shared locks.
func manyAccounts() []string {
	var ids []string
	for a := 'a'; a <= 'z'; a++ {
		for b := 'a'; b <= 'e'; b++ {
			ids = append(ids, "user-"+string(a)+string(b))
		}
	}
	return ids
}

func TestRequestsDoNotWaitForAnotherAccountToStart(t *testing.T) {
	driver := &fakeDriver{}
	var blocked atomic.Bool
	entered, release := make(chan struct{}), make(chan struct{})
	manager := newTestManager(t, "docker", driver, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" && blocked.CompareAndSwap(true, false) {
			close(entered)
			<-release
		}
		if !controlReply(w, r) {
			w.WriteHeader(http.StatusOK)
		}
	})
	ids := manyAccounts()
	for _, id := range append([]string{"slow"}, ids...) {
		if err := manager.CreateAccount(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range ids {
		if err := manager.Ensure(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	blocked.Store(true)
	started := make(chan error, 1)
	go func() { started <- manager.Ensure(t.Context(), "slow") }()
	<-entered
	finished := make(chan bool, 1)
	go func() {
		ok := true
		for _, id := range ids {
			ok = ok && controllerCall(manager, http.MethodGet, "/v1/sessions", id, "").Code == http.StatusOK
		}
		finished <- ok
	}()
	select {
	case ok := <-finished:
		if !ok {
			t.Error("a request to a running account failed")
		}
	case <-time.After(5 * time.Second):
		t.Error("a request waited for another account to start")
	}
	close(release)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
}
