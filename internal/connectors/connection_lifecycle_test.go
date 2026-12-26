package connectors

import (
	"context"
	"errors"
	"testing"
)

func TestRemovedConnectionIDIsNotReused(t *testing.T) {
	f := newFixture(t)
	name := "Notes"
	add := func() Connection {
		t.Helper()
		c, err := f.Add(t.Context(), Input{Service: custom, Name: &name, URL: "https://example.invalid/mcp", Values: map[string]string{"token": "synthetic"}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := add()
	called := 0
	f.options.Removing = func(ctx context.Context, id string) error {
		called++
		if id != first.ID {
			t.Fatalf("cleanup %q", id)
		}
		if _, err := f.store.connection(id); err != nil {
			t.Fatalf("cleanup after deletion: %v", err)
		}
		return nil
	}
	if err := f.Remove(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("cleanup calls: %d", called)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	second := add()
	if second.ID == first.ID {
		t.Fatalf("replacement inherited deleted identity %q", first.ID)
	}
	if _, err := f.store.connection(first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestRemoveKeepsConnectionWhenGrantCleanupFails(t *testing.T) {
	f := newFixture(t)
	name := "Notes"
	c, err := f.Add(t.Context(), Input{Service: custom, Name: &name, URL: "https://example.invalid/mcp", Values: map[string]string{"token": "synthetic"}})
	if err != nil {
		t.Fatal(err)
	}
	problem := errors.New("grant database unavailable")
	f.options.Removing = func(context.Context, string) error { return problem }
	if err := f.Remove(t.Context(), c.ID); !errors.Is(err, problem) {
		t.Fatal(err)
	}
	if _, err := f.store.connection(c.ID); err != nil {
		t.Fatal(err)
	}
}
