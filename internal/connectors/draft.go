package connectors

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"path"

	"kami/internal/approvals"
	"kami/internal/cards"
)

// gmailSend is a held call that sends a mail through Gmail.
type gmailSend struct {
	held heldRequest
	body map[string]json.RawMessage
	mail []byte
}

// readGmailSend reports false for every call with something that a draft card would
// not show. Such a call keeps the ordinary card with the exact request.
func readGmailSend(r approvals.Request) (gmailSend, bool) {
	var s gmailSend
	if r.Kind != requestKind || json.Unmarshal(r.Payload, &s.held) != nil {
		return s, false
	}
	in := s.held.Request
	address, err := url.Parse(in.URL)
	if err != nil || in.Method != "POST" || address.Host != "gmail.googleapis.com" || address.RawQuery != "" || len(in.Query) > 0 {
		return s, false
	}
	if ok, _ := path.Match("/gmail/v1/users/*/messages/send", address.Path); !ok || json.Unmarshal(in.Body, &s.body) != nil {
		return s, false
	}
	// The thread is where the mail is filed. It changes nothing for who gets it.
	for name := range s.body {
		if name != "raw" && name != "threadId" {
			return s, false
		}
	}
	var raw string
	if json.Unmarshal(s.body["raw"], &raw) != nil {
		return s, false
	}
	s.mail, err = decodeMail(raw)
	return s, err == nil
}

// WaitingDraft returns the mail that a request sends when it is allowed, if a draft
// card can show all of it. r needs its Payload.
func WaitingDraft(r approvals.Request) (cards.Draft, bool) {
	call, ok := readGmailSend(r)
	if !ok {
		return cards.Draft{}, false
	}
	draft, ok := cards.ReadMail(call.mail)
	if !ok {
		return cards.Draft{}, false
	}
	draft.ID, draft.Hash = r.ID, r.Hash
	if draft.Account == "" {
		draft.Account = call.held.Account
	}
	return draft, true
}

// editHeld writes the text that the owner sends into a held mail.
func editHeld(r approvals.Request, text cards.DraftText) (approvals.Card, error) {
	if _, ok := WaitingDraft(r); !ok {
		return approvals.Card{}, fmt.Errorf("%w: this change is not a draft", approvals.ErrInvalid)
	}
	call, _ := readGmailSend(r)
	mail, err := cards.EditMail(call.mail, text)
	if err != nil {
		return approvals.Card{}, err
	}
	if call.body["raw"], err = json.Marshal(base64.URLEncoding.EncodeToString(mail)); err != nil {
		return approvals.Card{}, err
	}
	if call.held.Request.Body, err = json.Marshal(call.body); err != nil {
		return approvals.Card{}, err
	}
	card := r.Card
	card.Detail = requestDetail(apiArgs{}, call.held.Request)
	card.Payload, err = json.Marshal(call.held)
	return card, err
}
