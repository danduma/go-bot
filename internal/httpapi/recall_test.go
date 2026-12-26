package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
)

func TestRecallRouteReadsSavedRecordsAndRespectsVisibility(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	host := &hostruntime.NativeHost{ReadSession: func(context.Context, string) (sessionformat.PhysicalArtifact, error) {
		return sessionformat.PhysicalArtifact{Events: []sessionformat.Event{{Seq: 6, Type: "turn/start", Data: json.RawMessage(`{"turn":3}`)}, {Seq: 7, Type: "user/message", Data: json.RawMessage(`{"source":{"kind":"memory-recall","owner":"owner-message","result":{"policy":"grep","notes":[{"path":"people/anna.md","mode":"mention"}]}}}`)}}}, nil
	}}
	for i := 0; i < 2; i++ { // A new handler after restart reads the same durable record.
		h := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/sessions/"+id+"/recall", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "people/anna.md") || !strings.Contains(w.Body.String(), "owner-message") {
			t.Fatalf("recall: %d %s", w.Code, w.Body.String())
		}
	}
	for turn, want := range map[string]bool{"3": true, "4": false} {
		w := httptest.NewRecorder()
		NewNativeHostHTTP(host, NativeWorkerHTTPOptions{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/sessions/"+id+"/recall?turn="+turn, nil))
		if w.Code != 200 || strings.Contains(w.Body.String(), "people/anna.md") != want {
			t.Fatalf("recall of turn %s: %d %s", turn, w.Code, w.Body.String())
		}
	}
	hidden := NewNativeHostHTTP(host, NativeWorkerHTTPOptions{SessionVisible: func(string) bool { return false }})
	w := httptest.NewRecorder()
	hidden.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/sessions/"+id+"/recall", nil))
	if w.Code != 404 {
		t.Fatalf("hidden recall: %d", w.Code)
	}
}

func TestRecallRouteNamesTheNotesThatKamiLookedUp(t *testing.T) {
	event := func(seq uint64, kind, data string) sessionformat.Event {
		return sessionformat.Event{Seq: seq, Type: kind, Data: json.RawMessage(data)}
	}
	call := func(seq uint64, id, name, args string) sessionformat.Event {
		raw, _ := json.Marshal(args)
		return event(seq, "assistant/message", `{"message":{"content":[{"type":"tool-call","id":"`+id+`","name":"`+name+`","arguments":`+string(raw)+`}]}}`)
	}
	result := func(seq uint64, id, text, more string) sessionformat.Event {
		raw, _ := json.Marshal(text)
		return event(seq, "tool/result", `{"message":{"toolCallId":"`+id+`"`+more+`,"content":[{"type":"text","text":`+string(raw)+`}]}}`)
	}
	records := sessionRecallRecords([]sessionformat.Event{
		event(1, "turn/start", `{"turn":1}`),
		event(2, "user/message", `{"source":{"kind":"memory-recall","owner":"a","result":{"policy":"folder","notes":[]}}}`),
		call(3, "c1", "memory", `{"action":"search","query":"trip"}`),
		result(4, "c1", `{"found":2,"notes":[{"path":"people/anna.md","title":"Anna"},{"path":"topics/travel/lisbon.md","title":"Lisbon"}]}`, ""),
		call(5, "c2", "memory", `{"action":"read","path":"memory/people/anna"}`),
		result(6, "c2", `{"path":"people/anna.md","title":"Anna","body":"Likes trains"}`, ""),
		call(7, "c3", "readfile", `{"path":"/root/harness/memory/me/food.md"}`),
		result(8, "c3", "Vegetarian", `,"source":{"memoryRead":true}`),
		call(9, "c4", "readfile", `{"path":"/root/harness/notes.md"}`),
		result(10, "c4", "Not a note", ""),
		call(11, "c5", "memory", `{"action":"read","path":"people/gone.md"}`),
		result(12, "c5", "not found", `,"isError":true`),
		event(13, "turn/start", `{"turn":2}`),
		event(14, "user/message", `{"source":{"kind":"memory-recall","owner":"b","result":{"policy":"folder","notes":[]}}}`),
	}, "")
	raw, _ := json.Marshal(records)
	if len(records) != 2 || len(records[1].Read) != 0 {
		t.Fatalf("records: %s", raw)
	}
	want := []recallRead{{"people/anna.md", "Anna", "read"}, {"topics/travel/lisbon.md", "Lisbon", "search"}, {"me/food.md", "", "read"}}
	if !slices.Equal(records[0].Read, want) {
		t.Fatalf("read: %s", raw)
	}
}
