package host

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	sessionformat "kami/harness/session"
	"kami/internal/connectors"
)

func TestSavedConnectRequestUsesStoredCardAndOriginalWork(t *testing.T) {
	events := []sessionformat.Event{
		{Type: "user/message", Data: json.RawMessage(`{"id":"m1","role":"user","content":[{"type":"text","text":"Find the synthetic meeting"}],"source":{"kind":"user"}}`)},
		{Type: "user/message", Data: json.RawMessage(`{"id":"m2","role":"user","content":[{"type":"text","text":"The time now"}],"source":{"kind":"time-context","form":"snapshot"}}`)},
		{Type: "tool/call", Data: json.RawMessage(`{"callId":"connect-call","name":"show_card"}`)},
		{Type: "user/message", Data: json.RawMessage(`{"id":"m3","role":"user","content":[{"type":"text","text":"A later message"}],"source":{"kind":"user"}}`)},
		{Type: "tool/result", Data: json.RawMessage(`{"message":{"toolCallId":"connect-call","isError":false},"meta":{"card":{"version":1,"component":"Connect","service":"google","text":"Connect Google","permissions":["mail"],"changes":true}}}`)},
	}
	request, err := savedConnectRequest(events, "connect-call")
	if err != nil || request.Service != "google" || len(request.Permissions) != 1 || !request.Changes || !strings.Contains(request.Continuation, "Find the synthetic meeting") || strings.Contains(request.Continuation, "A later message") || strings.Contains(request.Continuation, "The time now") {
		t.Fatalf("%+v %v", request, err)
	}
	for _, call := range []string{"", "unknown"} {
		if _, err := savedConnectRequest(events, call); !errors.Is(err, connectors.ErrNotFound) {
			t.Fatalf("unknown card: %v", err)
		}
	}
	for _, mutation := range []struct {
		event int
		raw   string
	}{
		{2, `{"callId":"connect-call","name":"another_tool"}`},
		{4, `{"message":{"toolCallId":"connect-call","isError":true},"meta":{"card":{"version":1,"component":"Connect","service":"google","text":"Connect"}}}`},
		{4, `{"message":{"toolCallId":"connect-call"},"meta":{"card":{"version":1,"component":"Choice","service":"google","text":"Connect"}}}`},
	} {
		copyEvents := append([]sessionformat.Event(nil), events...)
		copyEvents[mutation.event].Data = json.RawMessage(mutation.raw)
		if _, err := savedConnectRequest(copyEvents, "connect-call"); !errors.Is(err, connectors.ErrNotFound) {
			t.Errorf("imitation accepted: %v", err)
		}
	}
}
