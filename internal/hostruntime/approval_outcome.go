package hostruntime

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/google/uuid"

	sessionformat "kami/harness/session"
)

// outcomeSender names the Host's approvals as the sender of a message.
var outcomeSender = uuid.NewSHA1(uuid.NameSpaceOID, []byte("kami-approvals")).String()

// DeliverOutcome tells a chat, once per id, what came of a request to the owner.
// A quiet one waits for the chat's next turn instead of starting one. A chat that
// was deleted has nobody left to tell, which is not an error.
func (h *NativeHost) DeliverOutcome(ctx context.Context, sessionID, id, text string, quiet bool) error {
	return h.DeliverTaskOutcome(ctx, sessionID, outcomeSender, id, text, quiet)
}

// DeliverTaskOutcome does the same for news of a task, which the message names as its
// sender. So the turn that it starts can be held to what the task was held to.
func (h *NativeHost) DeliverTaskOutcome(ctx context.Context, sessionID, task, id, text string, quiet bool) error {
	runtime, err := h.scheduleRuntime(ctx, sessionID)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrHostSessionArchived) {
		return nil
	}
	if err != nil {
		return err
	}
	source := map[string]string{"kind": "agent-message", "form": "relay", "senderSessionId": task}
	if quiet { // The only kind of message that an idle chat leaves for its next turn.
		source = map[string]string{"kind": "schedule", "form": "notice"}
	}
	message, err := json.Marshal(map[string]any{
		"id": id, "role": "user", "source": source,
		"content": []map[string]string{{"type": "text", "text": text}},
	})
	if err != nil {
		return err
	}
	return runtime.acceptRelayOnce(ctx, id, message, quiet, nil)
}

// OpenTurn is the turn that is running, or 0. It takes no runtime lock: the turn itself asks
// while it holds the Agent, and accepting a message waits for the Agent under that lock.
func (r *NativeRuntime) OpenTurn() uint64 {
	session := r.written.Load()
	if session == nil {
		return 0
	}
	if boundary := session.TurnBoundary(sessionformat.LiveCut); boundary.Open {
		return boundary.Turn
	}
	return 0
}

// OpenTurnEvents is what the running turn holds so far, or nothing. Like OpenTurn, it takes
// no runtime lock.
func (r *NativeRuntime) OpenTurnEvents() []sessionformat.Event {
	session := r.written.Load()
	if session == nil {
		return nil
	}
	boundary := session.TurnBoundary(sessionformat.LiveCut)
	if !boundary.Open {
		return nil
	}
	return session.EventsFrom(boundary.OpenTurnStartSeq)
}

// WrittenEvents is the whole conversation, with what the running turn has not saved yet, or
// nothing before the chat is open. Like OpenTurn, it takes no runtime lock.
func (r *NativeRuntime) WrittenEvents() []sessionformat.Event {
	session := r.written.Load()
	if session == nil {
		return nil
	}
	return session.Events()
}
