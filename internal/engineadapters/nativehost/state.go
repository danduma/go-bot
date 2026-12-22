package nativehost

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"go-bot/enginebridge"
	sessionformat "go-bot/harness/session"
)

func messageID(raw json.RawMessage) string {
	var m struct{ ID string }
	_ = json.Unmarshal(raw, &m)
	return m.ID
}
func inputTurn(events []sessionformat.Event, id string) (turn uint64, reason string) {
	var current uint64
	for _, event := range events {
		switch event.Type {
		case "turn/start":
			var v struct{ Turn uint64 }
			_ = json.Unmarshal(event.Data, &v)
			current = v.Turn
		case "user/message":
			if messageID(event.Data) == id {
				turn = current
			}
		case "turn/end":
			var v struct {
				Turn   uint64
				Reason struct {
					Kind   string
					Reason struct{ Kind string }
				}
			}
			_ = json.Unmarshal(event.Data, &v)
			if turn != 0 && v.Turn == turn {
				if v.Reason.Kind == "aborted" && v.Reason.Reason.Kind == "user" {
					return turn, "cancelled"
				}
				return turn, v.Reason.Kind
			}
		}
	}
	return turn, ""
}
func (s *session) Inspect(ctx context.Context, ref enginebridge.RunRef) (enginebridge.RunState, error) {
	if err := s.check(ref); err != nil {
		return enginebridge.RunState{}, err
	}
	if err := ctx.Err(); err != nil {
		return enginebridge.RunState{}, err
	}
	// Read this first: events read after the runtime stopped are its last ones.
	stopped := s.stopped()
	events, err := s.runtime.DurableSessionEvents()
	if err != nil {
		return enginebridge.RunState{}, nativeError(err, "session_unavailable")
	}
	state := enginebridge.RunState{Admission: "unknown", Context: "unknown", Execution: "unknown"}
	turn, reason := inputTurn(events, ref.Handle)
	if turn != 0 {
		state.Admission = "accepted"
		state.Context = "applied"
		state.Execution = "running"
		if reason != "" {
			if reason == "completed" {
				state.Execution = "completed"
				state.ResultAvailable = true
			} else if strings.Contains(reason, "cancel") || reason == "user" {
				state.Execution = "cancelled"
			} else {
				state.Execution = "failed"
				state.Failure = turnFailure(events, turn)
			}
			return state, nil
		}
		if stopped != nil {
			return state, stopped
		}
		pending, err := s.runtime.PendingQuestions()
		if err != nil {
			return state, nativeError(err, "session_unavailable")
		}
		for _, p := range pending {
			if p.Turn == turn && p.State != "continued" {
				state.Execution = "waiting_input"
				break
			}
		}
		return state, nil
	}
	state, err = queuedInputState(events, ref.Handle)
	if err != nil {
		return state, nativeError(err, "storage_error")
	}
	if state.Execution == "queued" {
		if stopped != nil {
			return state, stopped
		}
		// Includes old accepted inbox items after upgrade. Missing configuration
		// is a reversible block, not proof that this accepted input failed.
		if err := s.engine.prepare(s.nativeID()); err != nil {
			state.Execution = "blocked"
			state.Failure = enginebridge.Failure(err, "engine_unavailable", "The execution engine is unavailable.")
			state.Failure.Rejected = false
		}
	}
	return state, nil
}

// stopped reports a runtime that will not advance any input again. The caller
// reopens the Session, whose journal then settles the interrupted turn.
func (s *session) stopped() error {
	if err := s.runtime.TerminationError(); err != nil {
		return nativeError(err, "session_unavailable")
	}
	select {
	case <-s.runtime.Done():
		return nativeFailure("session_unavailable")
	default:
		return nil
	}
}

// Read only structured error codes from the turn, never its raw diagnostic.
func turnFailure(events []sessionformat.Event, turn uint64) *enginebridge.Error {
	for _, event := range events {
		if event.Type != "turn/end" {
			continue
		}
		var end struct {
			Turn   uint64
			Reason struct {
				Kind  string
				Error struct {
					Code   string
					Status int
				}
				Reason struct{ Kind, Reason string }
			}
		}
		if json.Unmarshal(event.Data, &end) != nil || end.Turn != turn {
			continue
		}
		switch end.Reason.Kind {
		case "error":
			return modelFailure(end.Reason.Error.Code, end.Reason.Error.Status)
		case "blocked":
			return nativeFailure("permission_denied")
		case "max-tokens":
			return nativeFailure("execution_limit")
		case "aborted":
			if end.Reason.Reason.Kind == "hook" && end.Reason.Reason.Reason == "turn deadline exceeded" {
				return nativeFailure("timeout")
			}
			return nativeFailure("engine_unavailable")
		}
	}
	return nativeFailure("execution_failed")
}

func queuedInputState(events []sessionformat.Event, id string) (enginebridge.RunState, error) {
	state := enginebridge.RunState{Admission: "unknown", Context: "unknown", Execution: "unknown"}
	var inbox sessionformat.InboxState
	seen, cancelled := false, false
	for _, event := range events {
		if event.Type != "agent/inbox/spliced" {
			continue
		}
		var splice struct {
			Target       string
			Start        int
			RemovedCount int
			Inserted     []json.RawMessage
			Outcome      string
		}
		if err := json.Unmarshal(event.Data, &splice); err != nil {
			return state, err
		}
		for _, raw := range splice.Inserted {
			if messageID(raw) == id {
				seen = true
			}
		}
		before := inbox.NextTurn
		if splice.Target == "next-step" {
			before = inbox.NextStep
		}
		if splice.Outcome == "canceled" && splice.Start >= 0 && splice.RemovedCount >= 0 && splice.Start+splice.RemovedCount <= len(before) {
			for _, raw := range before[splice.Start : splice.Start+splice.RemovedCount] {
				if messageID(raw) == id {
					cancelled = true
				}
			}
		}
		var err error
		inbox, err = inbox.Next(event)
		if err != nil {
			return state, err
		}
	}
	if seen {
		state = enginebridge.RunState{Admission: "accepted", Context: "pending", Execution: "queued"}
		if cancelled {
			state.Execution = "cancelled"
		}
	}
	return state, nil
}

func (s *session) Result(ctx context.Context, ref enginebridge.RunRef) (enginebridge.FinalOutput, error) {
	state, err := s.Inspect(ctx, ref)
	if err != nil {
		return enginebridge.FinalOutput{}, err
	}
	if state.Execution != "completed" {
		return enginebridge.FinalOutput{}, enginebridge.NewError("result_not_ready", "input has not completed normally")
	}
	out := enginebridge.FinalOutput{Content: []enginebridge.ContentBlock{}}
	// Only text in the final assistant message of this input's turn qualifies.
	// Native assistant messages have no file/image attachments; deliverables
	// stay in the native presentation view, outside the execution result.
	events, err := s.runtime.DurableSessionEvents()
	if err != nil {
		return out, err
	}
	turn, _ := inputTurn(events, ref.Handle)
	out.ID = "turn:" + strconv.FormatUint(turn, 10) + ":final"
	var current uint64
	var last []json.RawMessage
	for _, event := range events {
		switch event.Type {
		case "turn/start":
			var v struct{ Turn uint64 }
			_ = json.Unmarshal(event.Data, &v)
			current = v.Turn
		case "assistant/message":
			if current == turn {
				var v struct {
					Message struct{ Content []json.RawMessage }
				}
				if json.Unmarshal(event.Data, &v) == nil {
					last = v.Message.Content
				}
			}
		}
	}
	for _, raw := range last {
		var b struct {
			Type string
			Text string
		}
		if json.Unmarshal(raw, &b) != nil {
			continue
		}
		if b.Type == "text" && b.Text != "" {
			out.Content = append(out.Content, enginebridge.ContentBlock{Type: "text", Text: b.Text})
		}
	}
	return out, nil
}
func (s *session) Cancel(ctx context.Context, ref enginebridge.RunRef) error {
	if err := s.check(ref); err != nil {
		return err
	}
	return s.runtime.CancelMessage(ctx, ref.Handle)
}
