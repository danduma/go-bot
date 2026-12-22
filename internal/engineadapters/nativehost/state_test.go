package nativehost

import (
	"encoding/json"
	"testing"

	"go-bot/enginebridge"
	sessionformat "go-bot/harness/session"
)

func queuedState(events ...sessionformat.Event) (enginebridge.RunState, error) {
	progress := inputProgress{id: "input"}
	for _, event := range events {
		progress.apply(event)
	}
	return progress.queued()
}

func TestClaimingInputIsNotMistakenForCancellation(t *testing.T) {
	insert := sessionformat.Event{Type: "agent/inbox/spliced", Data: json.RawMessage(`{"target":"next-turn","start":0,"inserted":[{"id":"input","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"task"}]}]}`)}
	claim := sessionformat.Event{Type: "agent/inbox/spliced", Data: json.RawMessage(`{"target":"next-turn","start":0,"removedCount":1,"inserted":[]}`)}
	state, err := queuedState(insert, claim)
	if err != nil {
		t.Fatal(err)
	}
	if state.Context != "pending" || state.Execution == "cancelled" {
		t.Fatalf("claim gap was misclassified: %+v", state)
	}
	cancel := sessionformat.Event{Type: "agent/inbox/spliced", Data: json.RawMessage(`{"target":"next-turn","start":0,"removedCount":1,"inserted":[],"outcome":"canceled"}`)}
	state, err = queuedState(insert, cancel)
	if err != nil {
		t.Fatal(err)
	}
	if state.Context != "pending" || state.Execution != "cancelled" {
		t.Fatalf("queued cancellation was not recognized: %+v", state)
	}
}
