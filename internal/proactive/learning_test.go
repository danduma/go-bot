package proactive

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestLearningOutcomesPersistAndDeduplicate(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "learning.json")
	store := &LearningStore{Path: path}
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	message := LearningMessage{MessageID: "fare-1", Kind: "fare-update", Topic: "travel", SentAt: at, Sources: []LearningSource{{SessionID: "travel", Seq: 12}}}
	if err := store.RecordMessage(ctx, message); err != nil {
		t.Fatal(err)
	}
	message.Sources = []LearningSource{{SessionID: "main", Seq: 20}}
	if err := store.RecordMessage(ctx, message); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordMessage(ctx, message); err != nil {
		t.Fatal(err)
	}
	rows, err := store.List(ctx, at.Add(48*time.Hour-time.Millisecond))
	if err != nil || len(rows) != 1 || rows[0].Outcome != "" || len(rows[0].Sources) != 2 {
		t.Fatalf("before ignored: %+v %v", rows, err)
	}
	store = &LearningStore{Path: path}
	rows, err = store.List(ctx, at.Add(48*time.Hour))
	if err != nil || rows[0].Outcome != Ignored || !rows[0].At.Equal(at.Add(48*time.Hour)) {
		t.Fatalf("ignored: %+v %v", rows, err)
	}
	opened := MessageOutcome{MessageID: "fare-1", Outcome: Opened, At: at.Add(time.Hour)}
	for range 2 {
		if err := store.RecordOutcome(ctx, opened); err != nil {
			t.Fatal(err)
		}
	}
	rows, _ = store.List(ctx, at.Add(72*time.Hour))
	if rows[0].Outcome != Opened || !rows[0].At.Equal(opened.At) || len(rows[0].Observations) != 1 {
		t.Fatalf("opening is interaction: %+v", rows)
	}
	if err := store.RecordOutcome(ctx, MessageOutcome{SessionID: "main", Seq: 20, Outcome: Dismissed, At: at.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordOutcome(ctx, MessageOutcome{SessionID: "travel", Seq: 12, Outcome: Answered, At: at.Add(73 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	rows, _ = (&LearningStore{Path: path}).List(ctx, at.Add(74*time.Hour))
	if len(rows) != 1 || rows[0].Outcome != Answered || len(rows[0].Observations) != 3 {
		t.Fatalf("late reaction: %+v", rows)
	}
	// An out-of-order device open cannot undo an answer.
	if err := store.RecordOutcome(ctx, MessageOutcome{MessageID: "fare-1", Outcome: Opened, At: at.Add(30 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	rows, _ = store.List(ctx, at.Add(74*time.Hour))
	if rows[0].Outcome != Answered {
		t.Fatal(rows)
	}
}

func TestLearningOnlyDistinctUninteractedMessagesBecomeIgnored(t *testing.T) {
	ctx := context.Background()
	store := &LearningStore{Path: filepath.Join(t.TempDir(), "learning.json")}
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	for _, id := range []string{"one", "two", "three"} {
		m := LearningMessage{MessageID: id, Kind: "fare-update", SentAt: at, Sources: []LearningSource{{SessionID: id, Seq: 1}}}
		if err := store.RecordMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	rows, _ := store.List(ctx, at.Add(48*time.Hour))
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	for _, row := range rows {
		if row.Outcome != Ignored {
			t.Fatal(row)
		}
	}
	if err := store.RecordOutcome(ctx, MessageOutcome{MessageID: "one", Outcome: Answered, At: at.Add(49 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	rows, _ = store.List(ctx, at.Add(50*time.Hour))
	ignored := 0
	for _, row := range rows {
		if row.Outcome == Ignored {
			ignored++
		}
	}
	if ignored != 2 {
		t.Fatalf("late answer must revise evidence: %+v", rows)
	}
	// Return values are detached, and reading never writes a preference.
	rows[0].Sources[0].SessionID = "changed"
	again, _ := store.List(ctx, at)
	if again[0].Sources[0].SessionID == "changed" {
		t.Fatal("list aliases stored state")
	}
}

func TestLearningReplyUsesLatestMessageInThatChat(t *testing.T) {
	ctx := context.Background()
	store := &LearningStore{Path: filepath.Join(t.TempDir(), "learning.json")}
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	for i, id := range []string{"old", "latest", "other-chat"} {
		sid := "main"
		if i == 2 {
			sid = "other"
		}
		if err := store.RecordMessage(ctx, LearningMessage{MessageID: id, Kind: "proactive", SentAt: at, Sources: []LearningSource{{SessionID: sid, Seq: uint64(i + 1)}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecordReply(ctx, "main", 9, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	rows, _ := store.List(ctx, at.Add(48*time.Hour))
	for _, row := range rows {
		want := Ignored
		if row.MessageID == "latest" {
			want = Answered
		}
		if row.Outcome != want {
			t.Fatalf("%s: %s", row.MessageID, row.Outcome)
		}
	}
}

func TestLearningRepeatedRepliesKeepOneAnswer(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "learning.json")
	store := &LearningStore{Path: path}
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	if err := store.RecordMessage(ctx, LearningMessage{MessageID: "fare", Kind: "schedule", SentAt: at, Sources: []LearningSource{{SessionID: "main", Seq: 2}}}); err != nil {
		t.Fatal(err)
	}
	// The first reply counts, in whatever order they are recorded.
	for i, after := range []time.Duration{2 * time.Hour, time.Hour, 3 * time.Hour, 4 * time.Hour} {
		if err := store.RecordReply(ctx, "main", uint64(i+3), at.Add(after)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := (&LearningStore{Path: path}).List(ctx, at.Add(5*time.Hour))
	if err != nil || len(rows) != 1 || len(rows[0].Observations) != 1 || rows[0].Outcome != Answered || !rows[0].At.Equal(at.Add(time.Hour)) {
		t.Fatalf("%+v %v", rows, err)
	}
}

func TestLearningDeviceEventsNameTheMessageOfTheirChat(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "learning.json")
	store := &LearningStore{Path: path}
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	device := func(chat, message string, outcome Outcome, after time.Duration) {
		t.Helper()
		if err := store.RecordOutcome(ctx, MessageOutcome{SessionID: chat, ChatMessageID: message, Outcome: outcome, At: at.Add(after)}); err != nil {
			t.Fatal(err)
		}
	}
	send := func(id, chat, message string, seq uint64) {
		t.Helper()
		if err := store.RecordMessage(ctx, LearningMessage{MessageID: id, Kind: "schedule", SentAt: at, Sources: []LearningSource{{SessionID: chat, Seq: seq, ChatMessageID: message}}}); err != nil {
			t.Fatal(err)
		}
	}
	// An open chat shows the reply before its turn is committed.
	device("travel", "a1", Opened, time.Second)
	device("travel", "requested", Answered, time.Second)
	send("fare-1", "travel", "a1", 3)
	send("fare-2", "travel", "a2", 7)
	send("fare-2", "main", "m2", 9)
	send("fare-3", "travel", "a3", 11)
	// The same ID in another chat is not this message.
	device("other", "a3", Opened, time.Minute)
	// Two devices show it, and its notification is cleared later.
	device("travel", "a1", Opened, time.Hour)
	device("travel", "a1", Dismissed, 2*time.Hour)
	// The relay in the main chat stands for the same message.
	device("main", "m2", Dismissed, time.Hour)

	rows, err := (&LearningStore{Path: path}).List(ctx, at.Add(48*time.Hour))
	if err != nil || len(rows) != 3 {
		t.Fatalf("%+v %v", rows, err)
	}
	for i, want := range []struct {
		outcome      Outcome
		at           time.Duration
		observations int
	}{{Opened, time.Second, 2}, {Dismissed, time.Hour, 1}, {Ignored, 48 * time.Hour, 0}} {
		if row := rows[i]; row.Outcome != want.outcome || !row.At.Equal(at.Add(want.at)) || len(row.Observations) != want.observations {
			t.Errorf("%s: %+v, want %+v", row.MessageID, row, want)
		}
	}
	// Opening a dismissed message, or a reaction, is newer evidence.
	device("travel", "a2", Opened, 3*time.Hour)
	device("travel", "a3", Answered, 50*time.Hour)
	rows, _ = store.List(ctx, at.Add(51*time.Hour))
	if rows[1].Outcome != Opened || rows[2].Outcome != Answered {
		t.Fatalf("%+v", rows)
	}
}
