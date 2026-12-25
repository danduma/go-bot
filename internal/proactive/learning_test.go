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
