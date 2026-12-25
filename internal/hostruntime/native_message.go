package hostruntime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"kami/harness/agent"
	sessionformat "kami/harness/session"
)

// messageTurn follows the claimed input, rather than the most recent unrelated turn.
func messageTurn(events []sessionformat.Event, id string) (turn uint64, ended, normal bool) {
	var current uint64
	for _, event := range events {
		switch event.Type {
		case "turn/start":
			var v struct{ Turn uint64 }
			if json.Unmarshal(event.Data, &v) == nil {
				current = v.Turn
			}
		case "user/message":
			var v struct{ ID string }
			if json.Unmarshal(event.Data, &v) == nil && v.ID == id {
				turn = current
			}
		case "turn/end":
			var v struct {
				Turn   uint64
				Reason struct{ Kind string }
			}
			if json.Unmarshal(event.Data, &v) == nil && turn != 0 && v.Turn == turn {
				return turn, true, v.Reason.Kind == "completed"
			}
		}
	}
	return turn, false, false
}

// MessageTurn reads completion for one admitted input in this shared Session.
func (r *NativeRuntime) MessageTurn(id string) (uint64, bool, bool, error) {
	events, err := r.DurableSessionEvents()
	if err != nil {
		return 0, false, false, err
	}
	turn, ended, normal := messageTurn(events, id)
	return turn, ended, normal, nil
}

// CurrentTurnEvents bounds request-policy inspection to the active turn of a
// long-lived service rather than copying its complete conversation history.
func (r *NativeRuntime) CurrentTurnEvents() ([]sessionformat.Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live == nil {
		return nil, errors.New("native worker is not ready")
	}
	boundary := r.live.Session.TurnBoundary(sessionformat.DurableCut)
	if !boundary.Open {
		return nil, nil
	}
	return r.live.Session.DurableEventsFrom(int(boundary.OpenTurnStartSeq))
}

// MessageResult reads only assistant text belonging to this exact input's
// completed turn. It does not substitute the latest, possibly unrelated reply.
func (r *NativeRuntime) MessageResult(id string) (turn uint64, ended, normal bool, text string, err error) {
	events, err := r.DurableSessionEvents()
	if err != nil {
		return 0, false, false, "", err
	}
	turn, ended, normal = messageTurn(events, id)
	if !ended {
		return turn, ended, normal, "", nil
	}
	var current uint64
	for _, event := range events {
		switch event.Type {
		case "turn/start":
			var v struct{ Turn uint64 }
			if json.Unmarshal(event.Data, &v) == nil {
				current = v.Turn
			}
		case "assistant/message":
			if current != turn {
				continue
			}
			var v struct {
				Message struct{ Content []struct{ Type, Text string } }
			}
			if json.Unmarshal(event.Data, &v) != nil {
				continue
			}
			var answer string
			for _, block := range v.Message.Content {
				if block.Type == "text" && block.Text != "" {
					answer += block.Text + "\n"
				}
			}
			if answer = sessionformat.SplitReply(answer).Text; strings.TrimSpace(answer) != "" {
				text = answer
			}
		}
	}
	return turn, ended, normal, text, nil
}

// CancelMessage preserves other queued input and only interrupts this input's open turn.
func (r *NativeRuntime) CancelMessage(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live == nil {
		return errors.New("native worker is not ready")
	}
	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	err := r.live.Agent.CancelQueuedMessage(flushCtx, id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, agent.ErrQueuedMessageNotFound) {
		return err
	}
	turn, ended, _ := messageTurn(r.live.Session.DurableEvents(), id)
	if turn == 0 || ended {
		return nil
	}
	started, closed := r.live.Session.TurnStatus(turn, sessionformat.DurableCut)
	if started && !closed && r.activeCancel != nil && !r.stopping {
		r.activeCancel(agent.ErrNativeUserCancellation)
	}
	return nil
}
