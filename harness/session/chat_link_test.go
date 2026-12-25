package sessionformat

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The link that the Host set stays with the message that answers it, and with no other.
func TestAMessageAboutATopicHasItsLink(t *testing.T) {
	event := func(seq uint64, kind, data string) Event {
		return Event{Type: kind, Seq: seq, Data: json.RawMessage(data)}
	}
	events := []Event{
		event(0, "turn/start", `{"turn":1}`),
		event(1, "user/message", `{"id":"relay","source":{"kind":"agent-message","delivery":{"id":"relay","link":{"topic":"travel","title":"Travel","sessionId":"chat","messageId":"detail","seq":7}}},"content":[{"type":"text","text":"x"}]}`),
		event(2, "assistant/message", `{"message":{"id":"looks","content":[{"type":"tool-call","name":"memory"}]}}`),
		event(3, "assistant/message", `{"message":{"id":"line","content":[{"type":"text","text":"Your flight is cancelled."}]}}`),
		event(4, "turn/end", `{"turn":1}`),
		event(5, "turn/start", `{"turn":2}`),
		event(6, "user/message", `{"id":"owner","source":{"kind":"user"},"content":[{"type":"text","text":"Thanks"}]}`),
		event(7, "assistant/message", `{"message":{"id":"other","content":[{"type":"text","text":"You're welcome."}]}}`),
	}
	marks, err := FoldChatMarks(events)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]MessageLink{"looks": {Topic: "travel", Title: "Travel", SessionID: "chat", MessageID: "detail", Seq: 7}}
	if !reflect.DeepEqual(marks.Links, want) || marks.Changed["looks"] != 3 {
		t.Fatalf("%+v, changed %v", marks.Links, marks.Changed)
	}
	// A turn that ended before anything was written leaves nothing for the next one.
	cut := append(append([]Event{}, events[:2]...), events[5:]...)
	if marks, err = FoldChatMarks(cut); err != nil || len(marks.Links) != 0 {
		t.Fatalf("%+v %v", marks.Links, err)
	}
}
