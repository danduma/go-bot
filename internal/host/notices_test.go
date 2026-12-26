package host

import (
	"encoding/json"
	"testing"

	sessionformat "kami/harness/session"
)

func TestOnlyUnpromptedRepliesReachThePhone(t *testing.T) {
	event := func(kind, data string) sessionformat.Event {
		return sessionformat.Event{Type: kind, Data: json.RawMessage(data)}
	}
	answer := event("assistant/message", `{"message":{"content":[{"type":"text","text":"Time to leave"}]}}`)
	from := func(kind string) sessionformat.Event {
		return event("user/message", `{"source":{"kind":"`+kind+`"}}`)
	}
	for _, test := range []struct {
		name   string
		events []sessionformat.Event
		want   string
	}{
		{"schedule", []sessionformat.Event{from("schedule"), answer}, "Time to leave"},
		{"background", []sessionformat.Event{from("agent-message"), answer}, "Time to leave"},
		{"user", []sessionformat.Event{from("user"), answer}, ""},
		{"user joins", []sessionformat.Event{from("schedule"), from("user"), answer}, ""},
		{"markers", []sessionformat.Event{from("schedule"), event("assistant/message", `{"message":{"content":[{"type":"text","text":"[[react:⏰]]\nTime to leave\n`+"```replies"+`\nOn my way\n`+"```"+`"}]}}`)}, "Time to leave"},
		{"only a reaction", []sessionformat.Event{from("schedule"), answer, event("assistant/message", `{"message":{"content":[{"type":"text","text":"[[react:⏰]]"}]}}`)}, "Time to leave"},
		{"notice and quiet result", []sessionformat.Event{event("user/message", `{"source":{"kind":"schedule","form":"notice"}}`), event("user/message", `{"source":{"kind":"agent-message","delivery":{"quiet":true}}}`), answer}, ""},
		{"silent", []sessionformat.Event{from("schedule")}, ""},
	} {
		if got := unpromptedReply(test.events); got != test.want {
			t.Errorf("%s: %q", test.name, got)
		}
	}
}
