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
		{Type: "user/message", Data: json.RawMessage(`{"message":{"content":[{"type":"text","text":"Find the synthetic meeting"}]}}`)},
		{Type: "tool/call", Data: json.RawMessage(`{"callId":"connect-call","name":"show_card"}`)},
		{Type: "user/message", Data: json.RawMessage(`{"message":{"content":[{"type":"text","text":"A later message"}]}}`)},
		{Type: "tool/result", Data: json.RawMessage(`{"message":{"toolCallId":"connect-call","isError":false},"meta":{"card":{"version":1,"component":"Connect","service":"google","text":"Connect Google"}}}`)},
	}
	request, err := savedConnectRequest(events, "connect-call")
	if err != nil || request.Service != "google" || !strings.Contains(request.Continuation, "Find the synthetic meeting") || strings.Contains(request.Continuation, "A later message") {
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
		{1, `{"callId":"connect-call","name":"another_tool"}`},
		{3, `{"message":{"toolCallId":"connect-call","isError":true},"meta":{"card":{"version":1,"component":"Connect","service":"google","text":"Connect"}}}`},
		{3, `{"message":{"toolCallId":"connect-call"},"meta":{"card":{"version":1,"component":"Choice","service":"google","text":"Connect"}}}`},
	} {
		copyEvents := append([]sessionformat.Event(nil), events...)
		copyEvents[mutation.event].Data = json.RawMessage(mutation.raw)
		if _, err := savedConnectRequest(copyEvents, "connect-call"); !errors.Is(err, connectors.ErrNotFound) {
			t.Errorf("imitation accepted: %v", err)
		}
	}
}
