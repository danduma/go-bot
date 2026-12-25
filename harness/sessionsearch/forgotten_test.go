package sessionsearch

import (
	"context"
	"path/filepath"
	"testing"

	"kami/harness/memory"
	"kami/harness/session"
)

// The journal and its cursor stay the same when something in it is forgotten.
func TestForgottenLeavesRowsThatWereIndexedBefore(t *testing.T) {
	dir := t.TempDir()
	forgotten, err := sessionformat.OpenForgotten(filepath.Join(dir, "forgotten.json"))
	if err != nil {
		t.Fatal(err)
	}
	events := []sessionformat.Event{
		historyEvent(0, "user/message", "user", "I live at Calle Luna 3"),
		historyEvent(1, "assistant/message", "assistant", "Noted, near the harbour."),
	}
	source := Source{
		List: func(context.Context, string, int) (sessionformat.SessionListPage, error) {
			return sessionformat.SessionListPage{Sessions: []sessionformat.Header{{ID: older, CreatedAt: 1}}}, nil
		},
		Snapshot: func(_ context.Context, _ string, cursor Cursor) (Snapshot, error) {
			return Snapshot{Cursor: Cursor{Next: len(events), Size: 100}, Events: events[cursor.Next:]}, nil
		},
		Forgotten: forgotten.Cuts,
	}
	open := func(name string) *Index {
		t.Helper()
		index, err := Open(t.Context(), filepath.Join(dir, name), "alice", source)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = index.Close() })
		return index
	}
	hits := func(index *Index, text string) int {
		t.Helper()
		found, err := index.Query(t.Context(), newer, Query{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return len(found.Sessions)
	}
	index := open("index.sqlite")
	if hits(index, "Calle") != 1 {
		t.Fatal("the message was not indexed")
	}
	phrases, err := memory.NewPhrases([]string{"Calle Luna 3"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := forgotten.Forget(older, func() ([]sessionformat.Event, error) { return events, nil }, phrases); err != nil {
		t.Fatal(err)
	}
	for name, index := range map[string]*Index{"old rows": index, "new index": open("rebuilt.sqlite")} {
		if hits(index, "Calle") != 0 || hits(index, "Removed") != 0 || hits(index, "harbour") != 1 {
			t.Fatalf("%s: search does not follow the forgetting", name)
		}
		read, err := index.Query(t.Context(), newer, Query{SessionID: older})
		if err != nil || len(read.Messages) != 2 || read.Messages[0].Content != sessionformat.ForgottenText {
			t.Fatalf("%s: read = %+v, %v", name, read, err)
		}
	}
}
