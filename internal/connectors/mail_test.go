package connectors

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kami/internal/testsupport/mailserver"
)

func (f *fixture) call(t *testing.T, method, path string, body any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(string(raw))))
	return w.Code, w.Body.String()
}

func TestMailServersAreSearchableAndReadOnly(t *testing.T) {
	inbox, pop := mailserver.StartIMAP(t, nil), mailserver.StartPOP3(t)
	inbox.Deliver(t, "INBOX", "From: ana@example.com\nSubject: Boiler\n\nThe engineer comes on Friday.\n", time.Now().Add(-time.Hour))
	pop.Set("uid-a", "From: bob@example.com\nSubject: Rent\n\nThe landlord wrote.\n")
	f := newFixture(t)
	f.options.TLS = inbox.Trust // Both have the same certificate.
	for _, each := range []struct {
		id, word string
		values   map[string]string
	}{{"imap", "engineer", inbox.Values()}, {"pop3", "landlord", pop.Values()}} {
		wrong := map[string]string{}
		for key, value := range each.values {
			wrong[key] = value
		}
		wrong["password"] = "hunter-two"
		if code, body := f.call(t, "POST", Path, Input{Service: each.id, Values: wrong}); code != http.StatusBadRequest || !strings.Contains(body, "does not accept this sign-in") || strings.Contains(body, "hunter-two") {
			t.Errorf("%s: wrong password: %d %s", each.id, code, body)
		}
		code, body := f.call(t, "POST", Path, Input{Service: each.id, Values: each.values})
		if code != http.StatusCreated || strings.Contains(body, mailserver.Password) || !strings.Contains(body, `"account":"me@example.com on 127.0.0.1"`) {
			t.Fatalf("%s: %d %s", each.id, code, body)
		}
		until(t, each.id+" is searchable", func() bool {
			return strings.Contains(f.find(t, Scope{All: true}, `{"query":"`+each.word+`"}`), each.id)
		})
		for _, change := range []string{`{"access":"write"}`, `{"shell":true}`} {
			if code, body := f.call(t, "PATCH", Path+"/"+each.id, json.RawMessage(change)); code != http.StatusBadRequest {
				t.Errorf("%s accepted %s: %s", each.id, change, body)
			}
		}
	}
	for _, tool := range f.Tools(Scope{All: true}) {
		if spec := tool.Spec(); spec.Name == "connected_api" || strings.Contains(spec.Description, "connected_api") {
			t.Error("mail servers have no web API:", spec.Description)
		}
	}
	if _, body := f.call(t, "GET", Path, nil); strings.Contains(body, mailserver.Password) || !strings.Contains(body, `"readOnly":true`) {
		t.Error("list:", body)
	}

	// New mail joins the copy, and deleted mail leaves it.
	pop.Set("uid-b", "From: bob@example.com\nSubject: Heating\n\nIt is fixed.\n")
	if err := f.Refresh(t.Context(), "pop3"); err != nil {
		t.Fatal(err)
	}
	if out := f.find(t, Scope{All: true}, `{"connection":"pop3"}`); !strings.Contains(out, "Heating") || strings.Contains(out, "Rent") {
		t.Error("after a change:", out)
	}
	// A password that stops working shows on the connection, and the copy stays.
	pop.Refuse("no")
	_ = f.Refresh(t.Context(), "pop3")
	if c, _ := f.get(t, "pop3"); c.Status != Failed || !strings.Contains(c.Error, "does not accept this sign-in") || c.Indexed[0].Items != 1 {
		t.Errorf("refused: %+v", c)
	}
}

func TestMailServerAddressIsChecked(t *testing.T) {
	f := newFixture(t)
	for _, wrong := range []map[string]string{{"host": "https://imap.example.com"}, {"host": "imap.example.com:993"}, {"port": "0"}, {"port": "imaps"}} {
		values := map[string]string{"host": "imap.example.com", "username": "me", "password": "p"}
		for key, value := range wrong {
			values[key] = value
		}
		if code, body := f.call(t, "POST", Path, Input{Service: "imap", Values: values}); code != http.StatusBadRequest || !strings.Contains(body, "enter the") {
			t.Errorf("%v: %d %s", wrong, code, body)
		}
	}
}
