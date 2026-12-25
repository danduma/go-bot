package connectors

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"kami/internal/approvals"
	"kami/internal/cards"
	"kami/thirdparty/accounts"
)

const sendMail = "https://gmail.googleapis.com/gmail/v1/users/me/messages/send"

const heldMail = "To: ana@example.com\r\nSubject: Friday\r\nIn-Reply-To: <1@example.com>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSee you at 9."

func mailBody(raw string) string {
	data, _ := json.Marshal(map[string]string{"raw": base64.URLEncoding.EncodeToString([]byte(raw)), "threadId": "t1"})
	return string(data)
}

func heldPost(address, body string) heldRequest {
	return heldRequest{Account: "me@example.com", Request: accounts.Request{Method: "POST", URL: address, Query: url.Values{}, Header: http.Header{}, Body: []byte(body)}}
}

func TestAHeldMailIsShownAndSentAsTheOwnerLeavesIt(t *testing.T) {
	d := newDesk(t)
	sent := make(chan approvals.Request, 1)
	// Stands for Gmail: it gets what would be sent.
	d.approvals.Register(requestKind, func(_ context.Context, r approvals.Request) (string, error) { sent <- r; return "Sent.", nil })
	google := Connection{ID: "google", Service: "google", Name: "Google", Account: "me@example.com"}
	for _, text := range []cards.DraftText{
		{To: "ana@example.com", Subject: "Friday", Body: "See you at 9."},
		{To: "bo@example.com", Cc: "ana@example.com", Subject: "Saturday", Body: "See you at 10.\nBo?"},
	} {
		held := heldPost(sendMail, mailBody(heldMail))
		if err := d.hold(mine("main"), google, requestKind, "They asked", requestDetail(apiArgs{}, held.Request), held); err != nil {
			t.Fatal(err)
		}
		list, err := d.approvals.WaitingIn("main")
		if err != nil || len(list) != 1 {
			t.Fatalf("%+v %v", list, err)
		}
		draft, ok := WaitingDraft(list[0])
		want := cards.Draft{ID: list[0].ID, Hash: list[0].Hash, Account: "me@example.com", DraftText: cards.DraftText{To: "ana@example.com", Subject: "Friday", Body: "See you at 9."}}
		if !ok || !reflect.DeepEqual(draft, want) {
			t.Fatalf("draft: %+v %v", draft, ok)
		}
		bad := text
		bad.To = "Ana"
		if _, err := d.approvals.AnswerEdited(draft.ID, draft.Hash, bad); !errors.Is(err, cards.ErrAddress) {
			t.Fatal(err)
		}
		answered, err := d.approvals.AnswerEdited(draft.ID, draft.Hash, text)
		if err != nil || !strings.Contains(answered.Detail, "To: ") || !strings.Contains(answered.Detail, text.Subject) {
			t.Fatalf("%+v %v", answered, err)
		}
		r := <-sent
		d.reported(t, approvals.Done)
		got, ok := WaitingDraft(r)
		if want.Hash, want.DraftText = r.Hash, text; !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("sent %+v, want %+v", got, want)
		}
		var out heldRequest
		var body map[string]string
		if err := errors.Join(json.Unmarshal(r.Payload, &out), json.Unmarshal(out.Request.Body, &body)); err != nil {
			t.Fatal(err)
		}
		if out.Account != "me@example.com" || out.Request.URL != sendMail || len(body) != 2 || body["threadId"] != "t1" {
			t.Fatalf("%+v %v", out, body)
		}
	}
}

// These keep the ordinary card, which shows the exact request.
func TestWhatADraftCannotShowIsNotADraft(t *testing.T) {
	good := heldPost(sendMail, mailBody(heldMail))
	withQuery, put := good, good
	withQuery.Request.Query = url.Values{"uploadType": {"media"}}
	put.Request.Method = "PUT"
	for name, held := range map[string]heldRequest{
		"another service":        heldPost("https://mail.example.com/gmail/v1/users/me/messages/send", mailBody(heldMail)),
		"another call":           heldPost("https://gmail.googleapis.com/gmail/v1/users/me/messages/import", mailBody(heldMail)),
		"another method":         put,
		"a query":                withQuery,
		"a query in the address": heldPost(sendMail+"?uploadType=media", mailBody(heldMail)),
		"another field":          heldPost(sendMail, strings.Replace(mailBody(heldMail), "threadId", "labelIds", 1)),
		"no mail":                heldPost(sendMail, `{"threadId":"t1"}`),
		"not base64":             heldPost(sendMail, `{"raw":"?"}`),
		"a hidden address":       heldPost(sendMail, mailBody("Reply-To: x@example.com\r\n"+heldMail)),
	} {
		payload, err := json.Marshal(held)
		if err != nil {
			t.Fatal(err)
		}
		r := approvals.Request{Draft: approvals.Draft{Kind: requestKind, Card: approvals.Card{Title: "Send?", Payload: payload}}}
		if draft, ok := WaitingDraft(r); ok {
			t.Errorf("%s: %+v", name, draft)
		}
		if _, err := editHeld(r, cards.DraftText{To: "ana@example.com"}); !errors.Is(err, approvals.ErrInvalid) {
			t.Errorf("%s can be edited: %v", name, err)
		}
	}
	payload, _ := json.Marshal(good)
	if _, ok := WaitingDraft(approvals.Request{Draft: approvals.Draft{Kind: toolKind, Card: approvals.Card{Payload: payload}}}); ok {
		t.Error("the call of a tool is a draft")
	}
}
