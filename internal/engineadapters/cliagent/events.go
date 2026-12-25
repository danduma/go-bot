package cliagent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/harness/clock"
	"kami/internal/cliagents/driver"
)

func (s *session) event(ev driver.Event) {
	if len(s.forgets) > 0 {
		ev.Text = cutEnd(ev, s.forgotten)
		ev = changeEvent(ev, s.cut)
	}
	if s.data.Picked != nil {
		s.engine.Backend.Observe(s.data.Picked.Account.ID, ev)
	}
	if ev.Kind == driver.Exited {
		s.lost(ev.Failure)
		return
	}
	if ev.Kind == driver.Text || ev.Kind == driver.Reasoning {
		kind := "text.delta"
		if ev.Kind == driver.Reasoning {
			kind = "reasoning.delta"
		}
		for _, r := range s.data.Runs {
			if !r.State.Terminal() && r.Sent && (r.Turn == ev.TurnID || r.Turn == "") {
				s.broadcast(r.ID, enginebridge.LiveEvent{Type: kind, Text: ev.Text})
			}
		}
		return
	}
	switch ev.Kind {
	case driver.SessionOpened:
		s.keep(ev.Text)
		if !s.data.Forgetting {
			s.data.SessionID = ev.Text
		}
	case driver.TurnStarted:
		s.atTool = s.atTool || s.data.Forgetting // Its first request would have what is forgotten.
		// A late inbox message can start another turn before the completion's
		// settling timer fires. Finish the old turn while it is still current.
		if s.pendingEnd != nil {
			ended := *s.pendingEnd
			s.pendingEnd = nil
			s.endTurn(ended)
		}
		s.turnLive = true
		s.currentTurn = ev.TurnID
		linked := false
		// A stopped message can still begin its turn before the CLI reads the interrupt.
		// That turn is not the turn of a message sent after it: Applied links that one.
		for _, r := range s.data.Runs {
			if r.Cancelled && r.Sent && r.Turn == "" {
				r.Turn = ev.TurnID
				linked = true
				break
			}
		}
		stopped := linked
		for _, r := range s.data.Runs {
			if !r.State.Terminal() && r.Sent && (r.Turn == "" && !stopped || r.State.Execution == "waiting") {
				r.Turn = ev.TurnID
				r.State.Execution = "running"
				r.Text = ""
				linked = true
			}
		}
		// Some CLIs start a fresh turn when a background command reports later.
		if !linked {
			id := uuid.NewString()
			r := &run{ID: id, Order: s.engine.serial.Add(1), At: clock.Now(), Sent: true, Turn: ev.TurnID, State: enginebridge.RunState{Admission: "accepted", Context: "applied", Execution: "running"}}
			s.data.Runs = append(s.data.Runs, r)
			if s.ticket == nil {
				s.ticket = s.engine.enqueue(s, r.Order)
			}
		}
		if s.ticket == nil {
			s.ticket = s.engine.enqueue(s, s.firstOrder())
		}
		select {
		case <-s.ticket.grant:
		default:
			// A late inbox item or background result can make a CLI start a
			// turn itself. Pause it until a Host turn slot is available.
			if s.conn != nil {
				s.data.BudgetPaused = true
				s.recover = true
				s.turnLive = false
				s.currentTurn = ""
				s.pendingEnd = nil
				for _, r := range s.data.Runs {
					if !r.State.Terminal() && r.Turn == ev.TurnID {
						r.State.Execution = "queued"
					}
				}
				_ = s.conn.Interrupt(s.life)
				s.closeConnection()
				_ = s.save("budget.queued", true)
				return
			}
		}
	case driver.Applied:
		source := ""
		for _, r := range s.data.Runs {
			if r.Message.ID == ev.MessageID {
				source = r.ID
				break
			}
		}
		for _, r := range s.data.Runs {
			if (r.Message.ID == ev.MessageID || source != "" && r.Follows == source) && !r.State.Terminal() {
				r.State.Context = "applied"
				r.State.Execution = "running"
				r.Turn = ev.TurnID
				if !r.RecoveryMessage {
					r.Recoveries = 0
				}
			}
		}
	case driver.Refused:
		for _, r := range s.data.Runs {
			if r.Message.ID != ev.MessageID || r.State.Terminal() {
				continue
			}
			switch {
			case r.Cancelled || ev.Outcome == driver.Cancelled:
				s.finish(r, "cancelled", nil)
			case ev.Failure != nil:
				if ev.Failure.Code == driver.QuotaUsedUp && s.move(ev.Failure) {
					break
				}
				s.finish(r, "failed", safeFailure(ev.Failure))
			default:
				r.Sent = false
				r.Steer = false
				r.State.Execution = "queued"
				r.Turn = ""
			}
		}
		// Before its turn began, no end of a turn follows the last refused message.
		if s.turnLive && s.currentTurn == "" && s.unproven() == 0 {
			s.turnLive = false
			s.release()
			s.engine.poolState(s.ref.Handle, s.conn, true, s.data.Background)
		}
	case driver.Said:
		for _, r := range s.data.Runs {
			if !r.State.Terminal() && r.Sent && r.Turn == ev.TurnID {
				r.Text = ev.Text
				r.Recoveries = 0
				r.QuietAt = clock.Now()
			}
		}
		s.data.Transcript = append(s.data.Transcript, "Assistant: "+ev.Text)
	case driver.ToolStarted, driver.ToolEnded:
		if ev.Kind == driver.ToolStarted {
			if s.tools == nil {
				s.tools = map[string]bool{}
			}
			s.tools[ev.ToolID] = true
			s.atTool = s.atTool || s.data.Forgetting
		} else {
			delete(s.tools, ev.ToolID)
		}
		for _, r := range s.data.Runs {
			if !r.State.Terminal() && r.Sent && r.Turn == ev.TurnID {
				if ev.Kind == driver.ToolStarted {
					r.Tools = append(r.Tools, ev.Label+": "+ev.Text)
				} else {
					r.Recoveries = 0
				}
				s.broadcast(r.ID, enginebridge.LiveEvent{Type: string(ev.Kind), Text: ev.Text, Label: ev.Label})
			}
		}
		if ev.Kind == driver.ToolStarted {
			s.data.Transcript = append(s.data.Transcript, "Tool: "+ev.Label+" "+ev.Text)
		}
	case driver.TurnEnded:
		// An old turn never finishes a newer one (agy closes its older prompt when
		// steering). Runs are linked by the Applied and TurnStarted evidence.
		if s.currentTurn == "" || ev.TurnID == s.currentTurn {
			copy := ev
			s.pendingEnd = &copy
		}
	case driver.Background:
		s.data.Background = ev.Running
		if s.data.Background == 0 {
			for _, r := range s.data.Runs {
				if r.State.Execution == "waiting" && len(s.data.Questions) == 0 && s.data.Helpers == 0 && !s.hasQueuedSteer() {
					s.finish(r, "completed", nil)
				}
			}
		}
	case driver.QuotaChanged:
		if ev.Quota != nil {
			for _, w := range ev.Quota.Windows {
				if w.UsedPercent >= 95 && w.ResetsAt.After(s.data.ResetAt) {
					s.data.ResetAt = w.ResetsAt
				}
			}
		}
	case driver.Notice:
		for _, r := range s.data.Runs {
			if !r.State.Terminal() {
				s.broadcast(r.ID, enginebridge.LiveEvent{Type: "notice", Text: ev.Text, Label: ev.Label})
			}
		}
	}
	_ = s.record(string(ev.Kind), &ev, ev.Kind == driver.Applied || ev.Kind == driver.TurnEnded || ev.Kind == driver.Background || ev.Kind == driver.Said)
}

// unproven counts the messages that were sent and whose turn has not begun. One that
// follows another was not sent itself.
func (s *session) unproven() (count int) {
	for _, r := range s.data.Runs {
		if !r.State.Terminal() && r.Sent && r.Turn == "" && r.Follows == "" {
			count++
		}
	}
	return count
}

// Queued corrections and question answers continue the task even when its last
// question has closed. Keep its run waiting while that continuation is queued.
func (s *session) hasQueuedSteer() bool {
	for _, r := range s.data.Runs {
		if r.Steer && !r.Sent && !r.Cancelled && !r.State.Terminal() {
			return true
		}
	}
	return false
}

func (s *session) endTurn(ev driver.Event) {
	if s.currentTurn != "" && s.currentTurn != ev.TurnID {
		return
	}
	s.turnLive = false
	s.currentTurn = ""
	s.tools = nil
	s.release()
	if ev.Failure != nil && ev.Failure.Code == driver.QuotaUsedUp && s.move(ev.Failure) {
		s.engine.poolState(s.ref.Handle, s.conn, true, s.data.Background)
		if s.data.OneOff && s.data.Background == 0 {
			s.closeConnection()
		}
		return
	}
	for _, r := range s.data.Runs {
		if r.State.Terminal() || r.Turn != ev.TurnID {
			continue
		}
		switch {
		case r.Cancelled:
			s.finish(r, "cancelled", nil)
		case ev.Outcome == driver.Failed:
			s.finish(r, "failed", turnFailure(ev))
		case ev.Outcome == driver.Cancelled:
			s.finish(r, "cancelled", nil)
		case len(s.data.Questions) > 0 || s.data.Helpers > 0 || s.data.Background > 0 || s.hasQueuedSteer():
			r.State.Execution = "waiting"
			r.QuietAt = clock.Now()
		default:
			s.finish(r, "completed", nil)
		}
	}
	s.engine.poolState(s.ref.Handle, s.conn, true, s.data.Background)
	_ = s.save("turn.settled", true)
	if s.data.OneOff && s.data.Background == 0 {
		s.closeConnection()
	}
}
func (s *session) finish(r *run, state string, f *enginebridge.Error) {
	if r.State.Terminal() {
		return
	}
	r.State.Execution = state
	r.State.Failure = copyJSON(f)
	r.State.ResultAvailable = state == "completed"
	notice := Notice{ID: "task:" + r.ID + ":result", Session: s.ref, Run: s.runRef(r), Failure: copyJSON(f)}
	if state == "completed" {
		text := r.Text
		if strings.TrimSpace(text) == "" {
			if len(r.Tools) > 0 {
				text = "Tools completed:\n- " + strings.Join(r.Tools, "\n- ")
			} else {
				text = "Completed the turn."
			}
		}
		if r.Note != "" {
			text += "\n" + r.Note
		}
		id := r.Turn
		if id == "" {
			id = r.ID
		}
		r.Output = enginebridge.FinalOutput{ID: id, Content: []enginebridge.ContentBlock{{Type: "text", Text: text}}}
		out := copyJSON(r.Output)
		notice.Output = &out
		if s.conn != nil && s.conn.Completed != nil {
			if err := s.conn.Completed(); err != nil {
				s.data.VersionError = err.Error()
			}
		}
	}
	s.data.Notices = append(s.data.Notices, noticeState{Notice: notice})
	s.closeSubscribers(r.ID)
	if state != "completed" {
		// After a handover one message goes on for all that shared the turn.
		for _, other := range s.data.Runs {
			if other.Follows == r.ID && other.Turn == "" {
				s.finish(other, state, f)
			}
		}
	}
}
func (s *session) quiet() {
	for _, r := range s.data.Runs {
		if r.State.Execution == "waiting" && s.data.Background > 0 && len(s.data.Questions) == 0 && s.data.Helpers == 0 && clock.Now().Sub(r.QuietAt) >= 10*time.Minute {
			r.Note = fmt.Sprintf("%d background command(s) are still running.", s.data.Background)
			s.finish(r, "completed", nil)
			_ = s.save("background.quiet", true)
		}
	}
}
func (s *session) notify() {
	if len(s.data.Notices) == 0 || s.engine.Notify == nil || s.diskErr != nil || s.deleted || s.life.Err() != nil {
		return
	}
	for i := range s.data.Notices {
		n := &s.data.Notices[i]
		if n.Accepted {
			continue
		}
		notice := copyJSON(n.Notice)
		notice.Parent = s.data.Options.Parent
		// Parent callbacks may query this engine. Never call them under its lock.
		s.mu.Unlock()
		err := s.engine.Notify(s.life, notice)
		s.mu.Lock()
		if s.life.Err() != nil {
			return
		}
		if err == nil {
			s.data.Notices[i].Accepted = true
			_ = s.save("notice.accepted", true)
		}
	}
}

// Ask and Helpers are used by the task/tool service. Waiting work releases its
// turn slot; only background commands make a waiting session active.
func (e *Engine) Ask(ctx context.Context, ref enginebridge.RunRef, q enginebridge.Interaction) error {
	raw, err := e.Resume(ctx, ref.Session)
	if err != nil {
		return err
	}
	s := raw.(*session)
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.find(ref)
	if err != nil {
		return err
	}
	if r.Cancelled || r.State.Terminal() || s.life.Err() != nil || e.stopping() {
		return enginebridge.NewError("invalid_input", "run has ended")
	}
	if q.ID == "" {
		q.ID = uuid.NewString()
	}
	if s.data.Questions == nil {
		s.data.Questions = map[string]enginebridge.Interaction{}
	}
	if _, ok := s.data.Questions[q.ID]; ok {
		return nil
	}
	s.data.Questions[q.ID] = q
	question := copyJSON(q)
	s.data.Notices = append(s.data.Notices, noticeState{Notice: Notice{ID: "task:" + r.ID + ":question:" + q.ID, Session: s.ref, Run: ref, Question: &question}})
	s.nudge()
	return s.save("question", true)
}
func (e *Engine) Helpers(ctx context.Context, ref enginebridge.RunRef, running int) error {
	raw, err := e.Resume(ctx, ref.Session)
	if err != nil {
		return err
	}
	s := raw.(*session)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err = s.find(ref); err != nil {
		return err
	}
	s.data.Helpers = running
	// The helper result is delivered as a message by the task service. Keep
	// its orchestrator waiting until that message starts the next turn.
	s.nudge()
	return s.save("helpers", true)
}

func turnFailure(ev driver.Event) *enginebridge.Error {
	if ev.Failure != nil {
		return safeFailure(ev.Failure)
	}
	return &enginebridge.Error{Code: driver.ExecutionFailed, Message: "CLI turn failed"}
}

// Questions and AnswerQuestion belong to the task/tool service, rather than
// enginebridge interactions. There is one question delivery path for workers.
func (e *Engine) Questions(ctx context.Context, ref enginebridge.RunRef) ([]enginebridge.Interaction, error) {
	raw, err := e.Resume(ctx, ref.Session)
	if err != nil {
		return nil, err
	}
	return raw.(*session).questions(ctx, ref)
}
func (e *Engine) AnswerQuestion(ctx context.Context, ref enginebridge.RunRef, a enginebridge.InteractionAnswer) error {
	raw, err := e.Resume(ctx, ref.Session)
	if err != nil {
		return err
	}
	return raw.(*session).answer(ctx, ref, a)
}
