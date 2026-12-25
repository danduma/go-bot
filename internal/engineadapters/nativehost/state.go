package nativehost

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"kami/enginebridge"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
)

func messageID(raw json.RawMessage) string {
	var m struct{ ID string }
	_ = json.Unmarshal(raw, &m)
	return m.ID
}

// inputProgress follows one accepted input through its Session journal. Each
// refresh reads only the events committed since the previous one, so polling a
// long conversation costs the same as polling a short one.
type inputProgress struct {
	id        string
	next      int
	current   uint64
	turn      uint64
	reason    string
	failure   *enginebridge.Error
	inbox     sessionformat.InboxState
	inboxErr  error
	seen      bool
	cancelled bool
}

func (p *inputProgress) refresh(runtime *hostruntime.NativeRuntime) error {
	events, reset, err := runtime.DurableSessionSuffix(p.next)
	if err != nil {
		return err
	}
	if reset {
		*p = inputProgress{id: p.id}
	}
	p.next += len(events)
	for _, event := range events {
		p.apply(event)
	}
	return nil
}

func (p *inputProgress) apply(event sessionformat.Event) {
	if p.reason != "" {
		return // The input's turn has ended.
	}
	switch event.Type {
	case "turn/start":
		var v struct{ Turn uint64 }
		_ = json.Unmarshal(event.Data, &v)
		p.current = v.Turn
	case "user/message":
		if messageID(event.Data) == p.id {
			p.turn = p.current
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
		if p.turn == 0 || v.Turn != p.turn {
			return
		}
		p.reason = v.Reason.Kind
		if v.Reason.Kind == "aborted" && v.Reason.Reason.Kind == "user" {
			p.reason = "cancelled"
		}
		p.failure = turnFailure([]sessionformat.Event{event}, p.turn)
	case "agent/inbox/spliced":
		if p.turn == 0 && p.inboxErr == nil {
			p.inboxErr = p.splice(event)
		}
	}
}

func (p *inputProgress) splice(event sessionformat.Event) error {
	var splice struct {
		Target       string
		Start        int
		RemovedCount int
		Inserted     []json.RawMessage
		Outcome      string
	}
	if err := json.Unmarshal(event.Data, &splice); err != nil {
		return err
	}
	for _, raw := range splice.Inserted {
		p.seen = p.seen || messageID(raw) == p.id
	}
	before := p.inbox.NextTurn
	if splice.Target == "next-step" {
		before = p.inbox.NextStep
	}
	if splice.Outcome == "canceled" && splice.Start >= 0 && splice.RemovedCount >= 0 && splice.Start+splice.RemovedCount <= len(before) {
		for _, raw := range before[splice.Start : splice.Start+splice.RemovedCount] {
			p.cancelled = p.cancelled || messageID(raw) == p.id
		}
	}
	var err error
	p.inbox, err = p.inbox.Next(event)
	return err
}

// queued describes an input that has not joined a turn.
func (p *inputProgress) queued() (enginebridge.RunState, error) {
	state := enginebridge.RunState{Admission: "unknown", Context: "unknown", Execution: "unknown"}
	if p.inboxErr != nil {
		return state, p.inboxErr
	}
	if p.seen {
		state = enginebridge.RunState{Admission: "accepted", Context: "pending", Execution: "queued"}
		if p.cancelled {
			state.Execution = "cancelled"
		}
	}
	return state, nil
}

// follow brings the progress of one input up to date. The caller holds s.mu.
func (s *session) follow(id string) (*inputProgress, error) {
	if s.progress.id != id {
		s.progress = inputProgress{id: id}
	}
	return &s.progress, s.progress.refresh(s.runtime)
}

func inputTurn(events []sessionformat.Event, id string) (turn uint64, reason string) {
	progress := inputProgress{id: id}
	for _, event := range events {
		progress.apply(event)
	}
	return progress.turn, progress.reason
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
	s.mu.Lock()
	defer s.mu.Unlock()
	progress, err := s.follow(ref.Handle)
	if err != nil {
		return enginebridge.RunState{}, nativeError(err, "session_unavailable")
	}
	state := enginebridge.RunState{Admission: "unknown", Context: "unknown", Execution: "unknown"}
	turn, reason := progress.turn, progress.reason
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
				failure := *progress.failure
				state.Failure = &failure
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
	state, err = progress.queued()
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
	var texts []string
	for _, raw := range last {
		var b struct {
			Type string
			Text string
		}
		if json.Unmarshal(raw, &b) != nil {
			continue
		}
		if b.Type == "text" && b.Text != "" {
			texts = append(texts, b.Text)
		}
	}
	// Other services draw no buttons, so the offered answers become a list.
	reply := sessionformat.SplitReply(strings.Join(texts, "\n\n"))
	text := reply.Text
	for i, option := range reply.Options {
		if i == 0 {
			text += "\n"
		}
		text += "\n- " + option
	}
	if strings.TrimSpace(text) != "" {
		out.Content = append(out.Content, enginebridge.ContentBlock{Type: "text", Text: text})
	}
	return out, nil
}
func (s *session) Cancel(ctx context.Context, ref enginebridge.RunRef) error {
	if err := s.check(ref); err != nil {
		return err
	}
	return s.runtime.CancelMessage(ctx, ref.Handle)
}
