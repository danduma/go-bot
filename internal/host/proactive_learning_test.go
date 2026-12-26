package host

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sessionformat "kami/harness/session"
	"kami/internal/proactive"
)

func TestLearningCommittedDeliveryAndOwnerReply(t *testing.T) {
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	b := &backgroundService{learning: &proactive.LearningStore{Path: filepath.Join(t.TempDir(), "learning.json")}}
	event := func(seq uint64, kind, data string) sessionformat.Event {
		return sessionformat.Event{Type: kind, Seq: seq, Time: at.UnixMilli(), Data: json.RawMessage(data)}
	}
	delivery := []sessionformat.Event{
		event(1, "user/message", `{"id":"delivery-one","source":{"kind":"agent-message"}}`),
		event(2, "assistant/message", `{"message":{"content":[{"type":"text","text":"Synthetic fare update"}]}}`),
	}
	b.observeLearningTurn("travel", "travel", delivery)
	// Topic relay and replay retain one logical message and two sources.
	relay := append([]sessionformat.Event(nil), delivery...)
	relay[1].Seq = 4
	b.observeLearningTurn("main", "", relay)
	b.observeLearningTurn("main", "", relay)
	rows, err := b.learning.List(context.Background(), at.Add(48*time.Hour))
	if err != nil || len(rows) != 1 || len(rows[0].Sources) != 2 || rows[0].Outcome != proactive.Ignored {
		t.Fatalf("%+v %v", rows, err)
	}
	owner := []sessionformat.Event{
		event(5, "user/message", `{"id":"owner-reply","source":{"kind":"user"}}`),
		event(6, "assistant/message", `{"message":{"content":[{"type":"text","text":"Requested answer"}]}}`),
	}
	owner[0].Time = at.Add(49 * time.Hour).UnixMilli()
	b.observeLearningTurn("main", "", owner)
	rows, _ = b.learning.List(context.Background(), at.Add(50*time.Hour))
	if len(rows) != 1 || rows[0].Outcome != proactive.Answered {
		t.Fatalf("requested reply tracked as proactive: %+v", rows)
	}
	section := b.learningSection(context.Background(), at.Add(50*time.Hour))
	if !strings.Contains(section.Text, `"outcome":"answered"`) || !strings.Contains(section.Text, `"sessionId":"travel"`) || strings.Contains(section.Text, `"outcome":"ignored"`) {
		t.Fatal(section.Text)
	}
}

func TestLearningDoesNotRecordSilentOrOwnerRequestedTurns(t *testing.T) {
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	b := &backgroundService{learning: &proactive.LearningStore{Path: filepath.Join(t.TempDir(), "learning.json")}}
	source := sessionformat.Event{Type: "user/message", Seq: 1, Time: at.UnixMilli(), Data: json.RawMessage(`{"id":"scheduled","source":{"kind":"schedule"}}`)}
	b.observeLearningTurn("main", "", []sessionformat.Event{source})
	b.observeLearningTurn("main", "", []sessionformat.Event{source,
		{Type: "user/message", Seq: 2, Time: at.UnixMilli(), Data: json.RawMessage(`{"id":"owner","source":{"kind":"user"}}`)},
		{Type: "assistant/message", Seq: 3, Time: at.UnixMilli(), Data: json.RawMessage(`{"message":{"content":[{"type":"text","text":"Requested reply"}]}}`)},
	})
	rows, err := b.learning.List(context.Background(), at.Add(48*time.Hour))
	if err != nil || len(rows) != 0 {
		t.Fatalf("%+v %v", rows, err)
	}
}

func TestLearningDeviceEventReachesTheBackgroundAgent(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Millisecond)
	path := filepath.Join(t.TempDir(), "learning.json")
	b := &backgroundService{learning: &proactive.LearningStore{Path: path}}
	event := func(seq uint64, kind, data string) sessionformat.Event {
		return sessionformat.Event{Type: kind, Seq: seq, Time: at.UnixMilli(), Data: json.RawMessage(data)}
	}
	// The first step only calls a tool. Clients draw both as one bubble with its ID.
	turn := []sessionformat.Event{
		event(1, "turn/start", `{"turn":1}`),
		event(2, "user/message", `{"id":"delivery","source":{"kind":"schedule"}}`),
		event(3, "assistant/message", `{"message":{"id":"first","content":[{"type":"tool-call","name":"web_search"}]}}`),
		event(4, "assistant/message", `{"message":{"id":"second","content":[{"type":"text","text":"SECRET-FARE"}]}}`),
	}
	if got, seq := announcedMessage(turn); got != "first" || seq != 4 {
		t.Fatalf("the notice names %q at %d", got, seq)
	}
	b.observeLearningTurn("travel", "travel", turn)
	if section := b.learningSection(context.Background(), at.Add(time.Hour)); strings.Contains(section.Text, `"outcome"`) {
		t.Fatalf("sending a message is no outcome: %s", section.Text)
	}
	if err := b.recordOwnerOutcome(context.Background(), "travel", "first", "dismissed"); err != nil {
		t.Fatal(err)
	}
	// A new Host still knows it, and nothing of what the message said is kept.
	b = &backgroundService{learning: &proactive.LearningStore{Path: path}}
	section := b.learningSection(context.Background(), at.Add(time.Hour))
	if !strings.Contains(section.Text, `"outcome":"dismissed"`) || strings.Contains(section.Text, "SECRET-FARE") {
		t.Fatal(section.Text)
	}
	if err := b.recordOwnerOutcome(context.Background(), "travel", "first", "ignored"); err == nil {
		t.Fatal("only the Host's clock makes a message ignored")
	}
}

func TestLearningOwnerReplyCreditsItsTarget(t *testing.T) {
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	event := func(seq uint64, kind, data string) sessionformat.Event {
		return sessionformat.Event{Type: kind, Seq: seq, Time: at.UnixMilli(), Data: json.RawMessage(data)}
	}
	for _, test := range []struct {
		name, chat, source, answered string
	}{
		{"unquoted", "main", `{"kind":"user"}`, "new"},
		{"late answer to a question", "main", `{"kind":"user-question-reply","callId":"call","outcome":"answered"}`, "new"},
		{"quoted earlier message", "main", `{"kind":"user","replyTo":{"messageId":"old-bubble","role":"assistant","text":"Fares"}}`, "old"},
		{"quoted requested answer", "main", `{"kind":"user","replyTo":{"messageId":"requested","role":"assistant","text":"Other"}}`, ""},
		{"quoted own message", "main", `{"kind":"user","replyTo":{"messageId":"owner-earlier","role":"user","text":"Mine"}}`, ""},
		{"same ID in another chat", "other", `{"kind":"user","replyTo":{"messageId":"old-bubble","role":"assistant","text":"Fares"}}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := &backgroundService{learning: &proactive.LearningStore{Path: filepath.Join(t.TempDir(), "learning.json")}}
			for i, id := range []string{"old", "new"} {
				seq := uint64(3 * i)
				b.observeLearningTurn("main", "", []sessionformat.Event{
					event(seq+1, "turn/start", `{}`),
					event(seq+2, "user/message", `{"id":"`+id+`","source":{"kind":"schedule"}}`),
					event(seq+3, "assistant/message", `{"message":{"id":"`+id+`-bubble","content":[{"type":"text","text":"Synthetic update"}]}}`),
				})
			}
			// What Kami writes back was asked for, so it is no delivery of its own,
			// even if a schedule joined the turn.
			reply := []sessionformat.Event{
				event(7, "turn/start", `{}`),
				event(8, "user/message", `{"id":"scheduled","source":{"kind":"schedule"}}`),
				event(9, "user/message", `{"id":"reply","source":`+test.source+`}`),
				event(10, "assistant/message", `{"message":{"id":"requested-reply","content":[{"type":"text","text":"Requested answer"}]}}`),
			}
			reply[2].Time = at.Add(time.Hour).UnixMilli()
			b.observeLearningTurn(test.chat, "", reply)
			rows, err := b.learning.List(context.Background(), at.Add(2*time.Hour))
			if err != nil || len(rows) != 2 {
				t.Fatalf("%+v %v", rows, err)
			}
			for _, row := range rows {
				want := proactive.Outcome("")
				if row.MessageID == test.answered {
					want = proactive.Answered
				}
				if row.Outcome != want {
					t.Errorf("%s: %q, want %q", row.MessageID, row.Outcome, want)
				}
			}
		})
	}
}

func TestLearningShowsTheLatestMessages(t *testing.T) {
	at := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	b := &backgroundService{learning: &proactive.LearningStore{Path: filepath.Join(t.TempDir(), "learning.json")}}
	for i := range learningRows + 1 {
		if err := b.learning.RecordMessage(t.Context(), proactive.LearningMessage{MessageID: fmt.Sprint("message-", i, "."), Kind: "schedule", SentAt: at.Add(time.Duration(i) * time.Hour), Sources: []proactive.LearningSource{{SessionID: "main", Seq: uint64(i + 1)}}}); err != nil {
			t.Fatal(err)
		}
	}
	text := b.learningSection(t.Context(), at.AddDate(1, 0, 0)).Text
	if strings.Count(text, `"messageId"`) != learningRows || strings.Contains(text, `"message-0."`) || !strings.Contains(text, fmt.Sprintf(`"message-%d."`, learningRows)) {
		t.Fatal(text)
	}
}
