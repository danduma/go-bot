package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"kami/harness/session"
)

func TestTheModelHearsOfAReactionOnceWithTheNextMessage(t *testing.T) {
	live, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, ID: "reactions", CreatedAt: 1, CWD: "/workspace"}, &nativeTestJournal{})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	model := &nativeInstructionModel{}
	loop, err := NewNativeLoop(live, model, "provider", "model", "system", nil, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loop.RunTextTurn(t.Context(), "book the train"); err != nil {
		t.Fatal(err)
	}
	var answer struct{ Message struct{ ID string } }
	for _, event := range live.DurableEvents() {
		if event.Type == "assistant/message" {
			if err := json.Unmarshal(event.Data, &answer); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := live.React(answer.Message.ID, "👍"); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"thanks", "and the hotel?"} {
		if _, err := loop.RunTextTurn(t.Context(), text); err != nil {
			t.Fatal(err)
		}
	}
	if len(model.observed) != 3 {
		t.Fatalf("%d model calls; a reaction must not start one", len(model.observed))
	}
	for index, want := range []int{0, 1, 1} { // The note stays in the conversation.
		notes := 0
		for _, message := range model.observed[index] {
			notes += strings.Count(message.Content, "The user reacted with 👍")
		}
		if notes != want {
			t.Fatalf("call %d has %d notes, want %d", index+1, notes, want)
		}
	}
	if err := sessionformat.ValidateV4Relationships(live.DurableEvents()); err != nil {
		t.Fatal(err)
	}
}
