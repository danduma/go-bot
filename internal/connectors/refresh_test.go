package connectors

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// Refresh returns only when a listing that began after the request is in the copy.
func TestRefreshWaitsForAListingOfItsOwn(t *testing.T) {
	f := newFixture(t)
	tasks := []map[string]any{{"id": "1", "content": "Renew passport"}}
	var hold atomic.Pointer[chan struct{}]
	serve := todo(&tasks)
	f.web.set(func(w http.ResponseWriter, r *http.Request) {
		if gate := hold.Load(); gate != nil && r.URL.Path == "/api/v1/tasks" {
			<-*gate
		}
		serve(w, r)
	})
	c, err := f.Add(t.Context(), Input{Service: "todoist", Values: map[string]string{"token": "good"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Refresh(t.Context(), c.ID); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	hold.Store(&gate)
	done := make(chan error, 3)
	for range 2 { // Requests at the same time are all answered.
		go func() { done <- f.Refresh(t.Context(), c.ID) }()
	}
	go func() { done <- f.Refresh(t.Context()) }()
	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := f.Refresh(short, c.ID); err == nil {
		t.Fatal("did not wait for the listing")
	}
	hold.Store(nil)
	close(gate)
	for range 3 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("a request was forgotten")
		}
	}
	if err := f.Refresh(t.Context(), "unknown"); err != nil {
		t.Fatal(err)
	}
}
