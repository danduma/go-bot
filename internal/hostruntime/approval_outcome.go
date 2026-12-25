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
	runtime, err := h.scheduleRuntime(ctx, sessionID)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrHostSessionArchived) {
		return nil
	}
	if err != nil {
		return err
	}
	source := map[string]string{"kind": "agent-message", "form": "relay", "senderSessionId": outcomeSender}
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
	return runtime.acceptRelayOnce(ctx, id, message, quiet)
}

// OpenTurn is the turn that is running, or 0.
func (r *NativeRuntime) OpenTurn() uint64 {
	r.mu.Lock()
	live := r.live
	r.mu.Unlock()
	if live == nil {
		return 0
	}
	if boundary := live.Session.TurnBoundary(sessionformat.LiveCut); boundary.Open {
		return boundary.Turn
	}
	return 0
}

// OpenTurnEvents is what the running turn holds so far, or nothing.
func (r *NativeRuntime) OpenTurnEvents() []sessionformat.Event {
	r.mu.Lock()
	live := r.live
	r.mu.Unlock()
	if live == nil {
		return nil
	}
	boundary := live.Session.TurnBoundary(sessionformat.LiveCut)
	if !boundary.Open {
		return nil
	}
	return live.Session.EventsFrom(boundary.OpenTurnStartSeq)
}
