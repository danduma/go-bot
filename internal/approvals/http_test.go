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
