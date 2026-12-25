package hostruntime

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

// DeliverProactive is a Go-owned, same-account delivery boundary. It is not a
// child-agent operation or a public route and never steers the user's turn. approval is for
// the Host, which finds it in the message's source; it can be nil.
func (h *NativeHost) DeliverProactive(ctx context.Context, mainID, senderID, messageID, text string, approval json.RawMessage) error {
	if !h.IsMainSession(mainID) {
		return errors.New("invalid proactive delivery target")
	}
	return h.DeliverRelay(ctx, mainID, senderID, messageID, text, approval, nil)
}

// DeliverRelay does the same for any chat of the account. delivery is what the Host has
// to know of the message later: it is saved as source.delivery.
func (h *NativeHost) DeliverRelay(ctx context.Context, chatID, senderID, messageID, text string, approval json.RawMessage, delivery any) error {
	if uuid.Validate(senderID) != nil || uuid.Validate(messageID) != nil || senderID == chatID || text == "" {
		return errors.New("invalid proactive delivery target")
	}
	runtime, err := h.scheduleRuntime(ctx, chatID) // ordinary cold resume, no Schedule delivery
	if err != nil {
		return err
	}
	if h.ReserveScheduleModel != nil {
		// As for a schedule: a topic where nobody has written has no model yet, and its
		// turn would never start.
		if err := h.ReserveScheduleModel(chatID); err != nil {
			return err
		}
	}
	source := map[string]any{"kind": "agent-message", "form": "relay", "senderSessionId": senderID}
	if approval != nil {
		source["approval"] = approval
	}
	if delivery != nil {
		source["delivery"] = delivery
	}
	message, err := json.Marshal(map[string]any{
		"id": messageID, "role": "user", "source": source,
		"content": []map[string]string{{"type": "text", "text": text}},
	})
	if err != nil {
		return err
	}
	return runtime.acceptRelayOnce(ctx, messageID, message, false)
}

// acceptRelayOnce saves a message unless the chat already has it. A quiet one does
// not start a turn.
func (r *NativeRuntime) acceptRelayOnce(ctx context.Context, id string, raw json.RawMessage, quiet bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live == nil || r.stopping || r.fatalErr != nil {
		return errors.New("Session is not available")
	}
	if quiet {
		_, err := r.live.Agent.InjectMessage(ctx, raw) // Does nothing for an ID it has.
		return err
	}
	seen := func(raw json.RawMessage) bool {
		var message struct {
			ID     string                `json:"id"`
			Source struct{ Kind string } `json:"source"`
		}
		return json.Unmarshal(raw, &message) == nil && message.ID == id && message.Source.Kind == "agent-message"
	}
	inbox := r.live.Session.Inbox()
	for _, message := range append(inbox.NextTurn, inbox.NextStep...) {
		if seen(message) {
			return nil
		}
	}
	if r.live.Session.HasRelayedMessage(id) {
		return nil
	}
	if _, err := r.live.Agent.AcceptMessage(ctx, raw); err != nil {
		return err
	}
	r.kick()
	return nil
}
