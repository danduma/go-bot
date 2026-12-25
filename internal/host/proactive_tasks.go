package host

import (
	"context"
	"encoding/json"
	"errors"

	sessionformat "kami/harness/session"
	"kami/internal/proactive"
)

// owns tells whether a chat is the background Agent's own conversation.
func (b *backgroundService) owns(chat string) bool {
	return chat != "" && chat == b.service.Snapshot().SessionID
}

// acceptTaskNews runs on the driver, before the turn that answers it. The message names the
// task as its sender, so that the turn is held to what the task was held to.
func (b *backgroundService) acceptTaskNews(ctx context.Context, _ proactive.State, news proactive.Message) error {
	if b.live.Session.HasRelayedMessage(news.ID) {
		return nil // A Host stopped after it was saved here.
	}
	message, err := json.Marshal(map[string]any{
		"id": news.ID, "role": "user",
		"source":  map[string]string{"kind": "agent-message", "form": "relay", "senderSessionId": news.Task},
		"content": []map[string]string{{"type": "text", "text": news.Text + "\n\nYour own task told you this. Decide what to do with it and whether the user should hear of it."}},
	})
	if err != nil {
		return err
	}
	_, err = b.live.Agent.AcceptMessage(ctx, message)
	return err
}

// events is called by tools of the Agent's own turn, which the driver waits for.
func (b *backgroundService) events() ([]sessionformat.Event, error) {
	if b.live == nil {
		return nil, errors.New("the background Agent is not running")
	}
	return b.live.Session.DurableEvents(), nil
}
