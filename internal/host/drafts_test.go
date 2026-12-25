package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/internal/approvals"
	"kami/internal/cards"
	"kami/internal/connectors"
)

func TestAWaitingMailIsADraftUntilTheOwnerSendsIt(t *testing.T) {
	f := newDeskFixture(t, "All right.")
	service, err := connectors.Open(t.Context(), connectors.Options{Path: filepath.Join(t.TempDir(), "connectors.sqlite"), Approvals: f.Service})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	sent := make(chan string, 2)
	// Stands for Gmail: it gets what would be sent.
	f.Register("connection.request", func(_ context.Context, r approvals.Request) (string, error) {
		sent <- r.Detail
		return "Sent.", nil
	})
	events, stop := f.native.SubscribeHostEvents()
	defer stop()
	next := func() []cards.Draft {
		t.Helper()
		for {
			select {
			case event := <-events:
				if event.Type != "drafts.state" {
					continue
				}
				raw, _ := json.Marshal(event)
				var got struct {
					Data struct{ Drafts []cards.Draft }
				}
				if err := json.Unmarshal(raw, &got); err != nil || event.SessionID != f.chat || !strings.Contains(string(raw), `"drafts":[`) {
					t.Fatalf("%s %v", raw, err)
				}
				return got.Data.Drafts
			case <-time.After(5 * time.Second):
				t.Fatal("no drafts on the stream")
			}
		}
	}

	raw := base64.URLEncoding.EncodeToString([]byte("To: ana@example.com\r\nSubject: Friday\r\n\r\nSee you at 9."))
	payload, _ := json.Marshal(map[string]any{"account": "me@example.com", "request": map[string]any{
		"Method": "POST", "URL": "https://gmail.googleapis.com/gmail/v1/users/me/messages/send", "Body": []byte(`{"raw":"` + raw + `"}`)}})
	r, err := f.Create(approvals.Draft{Kind: "connection.request", Origin: approvals.Origin{Chat: f.chat, Connection: "google"},
		Card: approvals.Card{Title: "Make a change in Google?", Detail: "To: ana@example.com", Payload: payload}})
	if err != nil {
		t.Fatal(err)
	}
	shown := next()
	if len(shown) != 1 || shown[0].ID != r.ID || shown[0].Hash != r.Hash || shown[0].Account != "me@example.com" || shown[0].Body != "See you at 9." {
		t.Fatalf("%+v", shown)
	}
	// Another kind of change waits in the same chat, and another chat has no drafts.
	f.ask("")
	if shown = next(); len(shown) != 1 || shown[0].ID != r.ID {
		t.Fatalf("%+v", shown)
	}
	if other, err := f.native.WaitingDrafts("another-chat"); err != nil || len(other) != 0 {
		t.Fatal(other, err)
	}

	answer := func(hash string) string {
		body, _ := json.Marshal(map[string]any{"allow": true, "hash": hash, "draft": map[string]string{"to": "bo@example.com", "subject": "Friday", "body": "See you at 10."}})
		return string(body)
	}
	f.call(f.handler(), "POST", "/v1/approvals/"+r.ID, answer("older"), 409)
	select {
	case detail := <-sent:
		t.Fatal("sent before the owner did", detail)
	default:
	}
	f.call(f.handler(), "POST", "/v1/approvals/"+r.ID, answer(r.Hash), 200)
	if shown = next(); len(shown) != 0 {
		t.Fatalf("still a draft: %+v", shown)
	}
	if detail := <-sent; !strings.Contains(detail, "bo@example.com") || !strings.Contains(detail, "See you at 10.") || strings.Contains(detail, "ana@example.com") {
		t.Fatal(detail)
	}
	// The chat hears what really went out.
	waitBackground(t, func() bool { return strings.Contains(f.journal(), "See you at 10.") })
	if len(sent) != 0 {
		t.Fatal("sent twice")
	}
}
