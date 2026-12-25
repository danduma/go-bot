package proactive

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
)

// News of a task is kept while background work is off and over a restart, and then
// wakes the Agent once for each message.
func TestTaskNewsWaitsForTheAgent(t *testing.T) {
	storage := FileStorage{Path: filepath.Join(t.TempDir(), "proactive.json")}
	turn, seen := uint64(0), make(chan string, 8)
	hooks := Hooks{
		Prepare: func(context.Context, State) error { return nil }, Collect: func(context.Context, State) error { return nil },
		AcceptNews: func(_ context.Context, _ State, news Message) error { seen <- news.Text; return nil },
		Execute: func(context.Context, State, WakeReason) (Completed, error) {
			turn++
			return Completed{Turn: turn, CompletedAt: time.Now().UnixMilli()}, nil
		},
	}
	service, err := NewService(storage, hooks)
	if err != nil {
		t.Fatal(err)
	}
	for _, news := range []Message{{ID: "one", Text: "first"}, {ID: "one", Text: "first"}, {ID: "two", Text: "second"}} {
		if err := service.TaskNews(news); err != nil {
			t.Fatal(err)
		}
	}
	if service, err = NewService(storage, hooks); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- service.Run(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case text := <-seen:
		t.Fatalf("%q was taken while background work is off", text)
	case <-time.After(50 * time.Millisecond):
	}
	if err := service.Configure(true, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"first", "second"} {
		select {
		case text := <-seen:
			if text != wanted {
				t.Fatalf("got %q, want %q", text, wanted)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%q did not reach the Agent", wanted)
		}
	}
	for end := time.Now().Add(5 * time.Second); len(service.Snapshot().News) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("news is still waiting")
		}
	}
	select {
	case text := <-seen:
		t.Fatalf("%q was taken twice", text)
	case <-time.After(50 * time.Millisecond):
	}
}
