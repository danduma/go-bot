//go:build sim

package sessionformat

import (
	"encoding/json"
	"testing"
	"time"

	"kami/harness/clock"
)

func TestEventsAreStampedWithTheSimulatedDate(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	s, err := NewLiveSession(Header{Type: "session", Version: 4, CreatedAt: 1, ID: "stamped", CWD: "/tmp"}, &memoryV4Journal{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	title := EventInput{Type: "session/title", Data: json.RawMessage(`{"title":"report"}`)}
	if _, err := s.Append(title); err != nil {
		t.Fatal(err)
	}
	if err := s.SelectModel(ModelSelection{Provider: "test", Model: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendBatch([]EventInput{title, title}); err != nil {
		t.Fatal(err)
	}
	if events := s.Events(); len(events) < 4 {
		t.Fatalf("%d events", len(events))
	}
	for _, event := range s.Events() {
		if event.Time != start.UnixMilli() {
			t.Errorf("%s is stamped %s", event.Type, time.UnixMilli(event.Time).UTC())
		}
	}
}
