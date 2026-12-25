package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	sessionformat "kami/harness/session"
	"kami/harness/sessionsearch"
)

func TestSessionSearchLabelsTopicsAndPutsCurrentTopicFirst(t *testing.T) {
	current := "00000000-0000-4000-8000-000000000001"
	same := "00000000-0000-4000-8000-000000000002"
	other := "00000000-0000-4000-8000-000000000003"
	index, err := sessionsearch.Open(t.Context(), filepath.Join(t.TempDir(), "search.sqlite"), "synthetic", sessionsearch.Source{
		List: func(context.Context, string, int) (sessionformat.SessionListPage, error) {
			return sessionformat.SessionListPage{Sessions: []sessionformat.Header{{ID: same, CreatedAt: 1}, {ID: other, CreatedAt: 2}}}, nil
		},
		Snapshot: func(_ context.Context, id string, cursor sessionsearch.Cursor) (sessionsearch.Snapshot, error) {
			stamp := int64(1)
			if id == other {
				stamp = 2
			}
			events := []sessionformat.Event{{Seq: 0, Time: stamp, Type: "user/message", Data: json.RawMessage(`{"source":{"kind":"user"},"content":[{"type":"text","text":"project notes"}]}`)}}
			return sessionsearch.Snapshot{Cursor: sessionsearch.Cursor{Next: 1, Size: 1}, Events: events[cursor.Next:]}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	tool := NativeSessionSearch{Index: index, SessionID: current, TopicOf: func(id string) string {
		if id == other {
			return "travel"
		}
		return "company"
	}}
	for _, query := range []string{`{}`, `{"limit":1}`, `{"query":"project","limit":1}`} {
		raw, err := tool.Execute(t.Context(), json.RawMessage(query))
		if err != nil {
			t.Fatal(err)
		}
		var out sessionsearch.Result
		if err = json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		want := 1
		if query == `{}` {
			want = 2
		}
		if len(out.Sessions) != want || out.Sessions[0].ID != same || out.Sessions[0].Topic != "company" {
			t.Fatalf("topic order: %s", raw)
		}
		if want == 2 && out.Sessions[1].Topic != "travel" {
			t.Fatalf("missing other-topic label: %s", raw)
		}
	}
}
