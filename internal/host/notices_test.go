package host

import (
	"encoding/json"
	"testing"

	sessionformat "go-bot/harness/session"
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
		{"silent", []sessionformat.Event{from("schedule")}, ""},
	} {
		if got := unpromptedReply(test.events); got != test.want {
			t.Errorf("%s: %q", test.name, got)
		}
	}
}
