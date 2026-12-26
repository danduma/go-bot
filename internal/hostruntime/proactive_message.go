package hostruntime

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	sessionformat "kami/harness/session"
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

// ErrChatBusy says that a chat is in the middle of an exchange.
var ErrChatBusy = errors.New("the chat is in the middle of an exchange")

// DeliverRelay does the same for any chat of the account. delivery is what the Host has
// to know of the message later: it is saved as source.delivery.
func (h *NativeHost) DeliverRelay(ctx context.Context, chatID, senderID, messageID, text string, approval json.RawMessage, delivery any) error {
	return h.relay(ctx, chatID, senderID, messageID, text, approval, delivery, nil)
}

// DeliverRelayInPause delivers only while the chat rests, and otherwise returns
// ErrChatBusy. allow sees everything that was said until then, and nothing can be said
// before the message is in; its error is returned. A message the chat has already is
// not looked at again.
func (h *NativeHost) DeliverRelayInPause(ctx context.Context, chatID, senderID, messageID, text string, approval json.RawMessage, delivery any, allow func([]sessionformat.Event) error) error {
	return h.relay(ctx, chatID, senderID, messageID, text, approval, delivery, allow)
}

func (h *NativeHost) relay(ctx context.Context, chatID, senderID, messageID, text string, approval json.RawMessage, delivery any, allow func([]sessionformat.Event) error) error {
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
	if allow != nil {
		// The owner's messages take this too, so none of them comes in between.
		runtime.admission.Lock()
		defer runtime.admission.Unlock()
	}
	return runtime.acceptRelayOnce(ctx, messageID, message, false, allow)
}

// acceptRelayOnce saves a message unless the chat already has it. A quiet one does
// not start a turn. With allow, the chat has to rest and allow has to agree.
func (r *NativeRuntime) acceptRelayOnce(ctx context.Context, id string, raw json.RawMessage, quiet bool, allow func([]sessionformat.Event) error) error {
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
	if allow != nil {
		// A turn that is open and that nobody runs was cut off by a stop. It is closed
		// before the message is taken, and no end of it will be told.
		if inbox.StartsTurn() || r.activeCancel != nil && r.live.Session.TurnBoundary(sessionformat.LiveCut).Open {
			return ErrChatBusy
		}
		if err := allow(r.live.Session.DurableEvents()); err != nil {
			return err
		}
	}
	if _, err := r.live.Agent.AcceptMessage(ctx, raw); err != nil {
		return err
	}
	r.kick()
	return nil
}

// Conversation is what was said here as the model may see it, without what the owner had
// Kami forget, and the messages that wait for a turn.
func (r *NativeRuntime) Conversation() ([]sessionformat.Event, sessionformat.InboxState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live == nil {
		return nil, sessionformat.InboxState{}, errors.New("native worker is not ready")
	}
	return r.live.Session.ModelEvents(), r.live.Session.Inbox(), nil
}
