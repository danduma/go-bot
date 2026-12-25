package channels

import (
	"context"
	"encoding/json"
	"fmt"

	"kami/internal/approvals"
)

// postKind names a post that waits for the owner. An ordinary reply in a channel
// is not held.
const postKind = "channel.post"

type heldPost struct {
	Channel string `json:"channel"`
	Text    string `json:"text"`
}

// hold saves a post for the owner to decide on. The channel is the connection of
// the request, so removing the channel withdraws it.
func (s *Service) hold(origin approvals.Origin, id, text string) error {
	ch, text, err := s.postable(id, text)
	if err != nil {
		return err
	}
	c, err := s.store.connection(ch.ConnectionID)
	if err != nil {
		return err
	}
	data, err := json.Marshal(heldPost{ch.ID, text})
	if err != nil {
		return err
	}
	origin.Connection = ch.ID
	_, err = s.options.Approvals.Create(approvals.Draft{Kind: postKind, Origin: origin,
		Card: approvals.Card{Title: fmt.Sprintf("Post in %q on %s?", ch.Name, serviceName(c.Service)), Detail: text, Payload: data}})
	return err
}

// postHeld hands an allowed post to the outbox, which delivers it.
func (s *Service) postHeld(_ context.Context, r approvals.Request) (string, error) {
	var held heldPost
	err := json.Unmarshal(r.Payload, &held)
	if err == nil {
		err = s.Post(held.Channel, held.Text)
	}
	if err != nil { // Post saves all of a message or nothing.
		return "", fmt.Errorf("%w: %w", approvals.ErrNotMade, err)
	}
	return "The message was handed to the service for delivery.", nil
}
