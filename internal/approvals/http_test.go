package approvals

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnswerOverHTTP(t *testing.T) {
	d := newDesk(t, nil)
	handler := d.Handler()
	call := func(method, id, body string, want int) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, Path+"/"+id, strings.NewReader(body)))
		if recorder.Code != want {
			t.Fatalf("%s %s: %d %s", method, body, recorder.Code, recorder.Body)
		}
		return recorder.Body.String()
	}
	r := d.ask(mail("travel", "Hello"))
	answer := func(allow bool, hash string) string {
		data, _ := json.Marshal(map[string]any{"allow": allow, "hash": hash})
		return string(data)
	}
	// Leaving out the decision is not a decision.
	for _, body := range []string{"", "{}", `{"hash":"` + r.Hash + `"}`, `{"allow":true}`, `{"allow":true,"hash":"` + r.Hash + `","by":"owner"}`} {
		call("POST", r.ID, body, 400)
	}
	call("GET", r.ID, "", 405)
	call("POST", "missing", answer(true, r.Hash), 404)
	if body := call("POST", r.ID, answer(true, "older"), 409); !strings.Contains(body, `"request_changed"`) || !strings.Contains(body, r.Hash) {
		t.Fatal(body)
	}
	if d.state(r.ID).State != Waiting {
		t.Fatal("a refused call was counted as an answer")
	}
	body := call("POST", r.ID, answer(true, r.Hash), 200)
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got["id"] != r.ID || got["chat"] != "travel" || got["detail"] != r.Detail || got["answeredBy"] != ByButton || got["payload"] != nil {
		t.Fatal(body)
	}
	d.reported(Done)
	if body := call("POST", r.ID, answer(false, r.Hash), 409); !strings.Contains(body, `"already_answered"`) || !strings.Contains(body, `"state":"done"`) {
		t.Fatal(body)
	}
	if d.sent() != "Hello" {
		t.Fatalf("sent %q", d.sent())
	}
}

func TestAnEditedDraftIsSentOverHTTP(t *testing.T) {
	d := newDesk(t, nil)
	d.RegisterEdit("send", editMail)
	d.Register("post", d.send)
	handler := d.Handler()
	call := func(id string, body map[string]any, want int, contains string) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("POST", Path+"/"+id, strings.NewReader(string(data))))
		if recorder.Code != want || !strings.Contains(recorder.Body.String(), contains) {
			t.Fatalf("%d %.300s", recorder.Code, recorder.Body)
		}
	}
	r := d.ask(mail("travel", "Hello"))
	long := strings.Repeat("A long line. ", 10_000)
	draft := func(to string) map[string]any { return map[string]any{"to": to, "subject": "Friday", "body": long} }
	call(r.ID, map[string]any{"allow": false, "hash": r.Hash, "draft": draft("ann@example.com")}, 400, "invalid_request")
	call(r.ID, map[string]any{"allow": true, "hash": r.Hash, "draft": map[string]any{"to": "ann@example.com", "body": "", "replyTo": "x"}}, 400, "invalid_request")
	call(r.ID, map[string]any{"allow": true, "hash": r.Hash, "draft": draft("")}, 400, "invalid_address")
	call(r.ID, map[string]any{"allow": true, "hash": "older", "draft": draft("ann@example.com")}, 409, "request_changed")
	if d.sent() != "" || d.state(r.ID).State != Waiting {
		t.Fatal("a refused call was counted as an answer")
	}
	for range 2 {
		call(r.ID, map[string]any{"allow": true, "hash": r.Hash, "draft": draft("ann@example.com")}, 200, `"answeredBy":"button"`)
	}
	d.reported(Done)
	if d.sent() != strings.TrimSpace("Hello -> "+long) {
		t.Fatalf("sent %.100q", d.sent())
	}
	// Only a mail can be edited.
	other := mail("travel", "Hello")
	other.Kind = "post"
	r = d.ask(other)
	call(r.ID, map[string]any{"allow": true, "hash": r.Hash, "draft": draft("ann@example.com")}, 400, "invalid_request")
	if d.state(r.ID).State != Waiting {
		t.Fatal("allowed without the edit")
	}
}
