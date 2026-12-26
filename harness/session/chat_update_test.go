package sessionformat

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The answer that the Host names is marked once its correction can be read, and only then.
func TestACorrectionMarksTheEarlierAnswer(t *testing.T) {
	event := func(seq uint64, kind, data string) Event {
		return Event{Type: kind, Seq: seq, Data: json.RawMessage(data)}
	}
	events := []Event{
		event(0, "turn/start", `{"turn":1}`),
		event(1, "user/message", `{"id":"owner","source":{"kind":"user"},"content":[{"type":"text","text":"When?"}]}`),
		event(2, "assistant/message", `{"message":{"id":"wrong","content":[{"type":"text","text":"At 15:12."}]}}`),
		event(3, "turn/end", `{"turn":1}`),
		event(4, "turn/start", `{"turn":2}`),
		event(5, "user/message", `{"id":"relay","source":{"kind":"agent-message","delivery":{"id":"relay","corrects":"wrong"}},"content":[{"type":"text","text":"x"}]}`),
		event(6, "assistant/message", `{"message":{"id":"looks","content":[{"type":"tool-call","name":"memory"}]}}`),
		event(7, "assistant/message", `{"message":{"id":"right","content":[{"type":"text","text":"At 14:52, not 15:12."}]}}`),
		event(8, "turn/end", `{"turn":2}`),
		event(9, "turn/start", `{"turn":3}`),
		event(10, "user/message", `{"id":"next","source":{"kind":"user"},"content":[{"type":"text","text":"Thanks"}]}`),
		event(11, "assistant/message", `{"message":{"id":"other","content":[{"type":"text","text":"You're welcome."}]}}`),
	}
	marks, err := FoldChatMarks(events)
	if want := map[string]MessageUpdate{"wrong": {MessageID: "looks", Seq: 7}}; err != nil || !reflect.DeepEqual(marks.Updates, want) || marks.Changed["wrong"] != 7 {
		t.Fatalf("%+v, changed %v, %v", marks.Updates, marks.Changed, err)
	}
	cut := append(append([]Event{}, events[:6]...), events[9:]...)
	if marks, err = FoldChatMarks(cut); err != nil || len(marks.Updates) != 0 {
		t.Fatalf("%+v %v", marks.Updates, err)
	}
}
