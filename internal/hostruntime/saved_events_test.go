package hostruntime

import (
	"context"
	"slices"
	"testing"
	"time"

	"kami/harness/assembly"
	sessionformat "kami/harness/session"
)

func TestSavedEventsAreHandedOnOnceInOrderAndWithoutHistory(t *testing.T) {
	store := &nativeRuntimeStore{}
	var before int
	for _, resume := range []bool{false, true} {
		seen, stopped := make(chan sessionformat.Event, 500), make(chan struct{})
		worker := &NativeRuntime{
			Factory:  nativeRuntimeTestFactory(t, store, nativeRuntimeModel{}),
			Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "saved-events", Workspace: "/workspace"},
			EventsSaved: func(ctx context.Context, events []sessionformat.Event) {
				for _, event := range events {
					seen <- event
					if event.Type == "turn/end" {
						go func() { <-ctx.Done(); close(stopped) }()
					}
				}
			},
		}
		if err := worker.Start(t.Context(), resume); err != nil {
			t.Fatal(err)
		}
		if _, err := worker.SubmitText(t.Context(), "Hello"); err != nil {
			t.Fatal(err)
		}
		var kinds []string
		next := -1
		for deadline := time.After(10 * time.Second); !slices.Contains(kinds, "turn/end"); {
			select {
			case event := <-seen:
				if int(event.Seq) < before || next >= 0 && int(event.Seq) != next {
					t.Fatalf("event %d after %d, and %d are history", event.Seq, next-1, before)
				}
				next = int(event.Seq) + 1
				kinds = append(kinds, event.Type)
			case <-deadline:
				t.Fatalf("no end of the turn: %v", kinds)
			}
		}
		accepted, claimed := slices.Index(kinds, "agent/inbox/spliced"), slices.Index(kinds, "user/message")
		if accepted < 0 || claimed < accepted {
			t.Fatalf("%v", kinds)
		}
		if err := worker.Close(); err != nil {
			t.Fatal(err)
		}
		// What an observer started for this chat ends with it.
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
			t.Fatal("the context outlives the chat")
		}
		before = len(store.events)
	}
}
