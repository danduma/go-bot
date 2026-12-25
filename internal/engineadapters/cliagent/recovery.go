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

func (s *session) lost(f *enginebridge.Error) {
	// A process may exit after its final event but before the small event batch
	// settles. Preserve that completion rather than manufacturing a recovery.
	if s.pendingEnd != nil {
		ev := *s.pendingEnd
		s.pendingEnd = nil
		s.endTurn(ev)
	}
	// Close also releases the installed version lease. Its event channel must be
	// drained even when this process was evicted for the process cap.
	s.closeConnection()
	s.turnLive = false
	s.currentTurn = ""
	s.pendingEnd = nil
	s.tools = nil
	working := false
	for _, r := range s.data.Runs {
		if !r.State.Terminal() && r.Sent {
			working = true
		}
	}
	if working {
		s.recover = true
		_ = s.save("process.lost", true)
	}
	s.release()
	s.schedule()
}
func (s *session) restore() error {
	var first *run
	for _, r := range s.data.Runs {
		if !r.State.Terminal() {
			if first == nil {
				first = r
			}
			// Waiting for the owner or for helpers is a normal pause, not a stopped CLI turn.
			paused := r.State.Execution == "waiting" && (len(s.data.Questions) > 0 || len(s.data.Helpers) > 0) && s.data.Background == 0
			if (r.Sent || r.State.Execution == "waiting") && !s.data.BudgetPaused && !paused {
				r.Recoveries++
				if r.Recoveries >= 2 {
					return enginebridge.NewError(driver.ExecutionFailed, "CLI stopped twice without making progress")
				}
			}
		}
	}
	if first == nil {
		return nil
	}
	if err := s.save("recovery.started", true); err != nil {
		return err
	}
	if err := s.open(first); err != nil {
		if first = s.unfinished(); first == nil || enginebridge.Code(err) != driver.SessionMissing {
			return err
		}
		s.data.SessionID = ""
		s.handover(first, "The earlier CLI session could not be found.")
		return s.save("session.missing", true)
	}
	var history []driver.Turn
	conn := s.conn
	err := s.unlocked(func(ctx context.Context) (err error) {
		history, err = conn.History(ctx)
		return err
	})
	if err != nil {
		return err
	}
	if s.data.Forgetting {
		return nil // The history has what is forgotten.
	}
	s.stopRuns()
	background := s.data.Background
	if !s.wanted() {
		background = 0 // Stopped meanwhile, so nobody needs to hear of it.
	}
	s.data.Background = 0
	// Look up every unproven message, including messages written after the last
	// completed turn. A queued vendor inbox item is not sent again. All are looked up
	// before any run ends, because one can continue the work of another.
	places := map[*run]place{}
	var latest place // the last turn that a message for waiting work got to
	inbox := false   // such a message is in the CLI's own queue
	for _, r := range s.data.Runs {
		if r.State.Terminal() {
			continue
		}
		at := s.locate(r, history)
		places[r] = at
		switch {
		case at.turn == nil:
			if r.State.Context != "applied" || !r.Sent {
				r.Sent = false
				r.Turn = ""
				r.State.Execution = "queued"
			}
		case !r.continues():
		case at.queued:
			inbox = true
		case latest.turn == nil || at.index > latest.index:
			// A correction can be newer than a queued message and still join an older turn.
			latest = at
		}
	}
	var continuing []*run
	for _, r := range s.data.Runs {
		if r.State.Terminal() {
			continue
		}
		found, queued := places[r].turn, places[r].queued
		waited := r.State.Execution == "waiting"
		if waited && latest.turn != nil {
			found, queued = latest.turn, false // As when a turn starts while the Host runs.
		}
		if found == nil {
			if r.Sent {
				continuing = append(continuing, r)
			}
			continue
		}
		r.Sent = true
		r.Turn = found.ID
		if queued {
			r.State.Context = "pending"
			r.State.Execution = "running"
			s.turnLive = true
			s.currentTurn = found.ID
			continue
		}
		if r.State.Context != "applied" {
			s.relayed(r, "delivered")
		}
		r.State.Context = "applied"
		r.Text = found.Final
		switch {
		case found.Outcome == driver.Completed:
			if s.pausedByTask() || waited && inbox {
				r.State.Execution = "waiting"
			} else {
				s.finish(r, "completed", nil)
			}
		case found.Outcome == driver.Failed:
			s.finish(r, "failed", &enginebridge.Error{Code: driver.ExecutionFailed, Message: "CLI recorded a failed turn before restart"})
		case found.Outcome == driver.Cancelled && r.Cancelled:
			s.finish(r, "cancelled", nil)
		default:
			continuing = append(continuing, r)
		}
	}
	if len(continuing) > 0 {
		// One continuation wakes every run that shared the interrupted turn. The
		// original input is already in History and must not be executed again.
		primary := continuing[0]
		text := "Kami restarted. Check what is already done, then continue."
		if s.data.BudgetPaused {
			text = "Kami paused this turn while other tasks were running. Check what is already done, then continue."
		}
		if background > 0 {
			text += " Background commands died with the container; restart only what is still needed."
		}
		s.continueWith(primary, text)
		for _, r := range continuing[1:] {
			r.Follows = primary.ID
			r.State.Execution = "waiting"
			r.Turn = ""
		}
	} else if background > 0 {
		// The completed turn itself is not continued. Only a lost background command
		// needs a new turn, which has its own run and notice.
		id := uuid.NewString()
		s.data.Runs = append(s.data.Runs, &run{ID: id, Order: s.engine.serial.Add(1), At: clock.Now(), Message: driver.Message{ID: id, Text: "Kami restarted. Background commands died with the container; check whether they still need to run."}, State: enginebridge.RunState{Admission: "accepted", Context: "pending", Execution: "queued"}, RecoveryMessage: true})
	}
	s.data.Shutdown = false
	s.data.BudgetPaused = false
	s.engine.poolState(s.ref.Handle, s.conn, !s.turnLive, 0)
	return s.save("recovered", true)
}

// place is where a message is in the CLI's own record.
type place struct {
	turn   *driver.Turn // nil if it is not there
	index  int          // of the turn in the history
	queued bool         // it waits in the CLI's queue
}

func (s *session) locate(r *run, history []driver.Turn) place {
	messageID := r.Message.ID
	if r.Follows != "" {
		for _, leader := range s.data.Runs {
			if leader.ID == r.Follows {
				messageID = leader.Message.ID
				break
			}
		}
	}
	// An applied run can span several turns after a question answer. Its
	// recorded turn is newer evidence than the original message's history.
	if r.State.Context == "applied" && r.Turn != "" {
		messageID = ""
	}
	for i := range history {
		turn := &history[i]
		if messageID == "" {
			if turn.ID == r.Turn {
				return place{turn: turn, index: i}
			}
			continue
		}
		for _, m := range turn.Messages {
			if m.ID == messageID || m.ID == "" && strings.Contains(m.Text, messageID) {
				return place{turn: turn, index: i, queued: m.Queued}
			}
		}
	}
	return place{}
}

func (s *session) continueWith(r *run, text string) {
	r.Message = driver.Message{ID: uuid.NewString(), Text: text}
	r.Sent = false
	r.Steer = false
	r.Turn = ""
	r.Text = ""
	r.RecoveryMessage = true
	r.State.Execution = "queued"
}
func (s *session) handover(primary *run, reason string) {
	var text strings.Builder
	text.WriteString(reason + "\nContinue the same task in this folder. Earlier file changes are already in the folder; check them before repeating work.\n\n")
	text.WriteString(strings.Join(s.data.Transcript, "\n\n"))
	// Inputs that never reached the old process still belong to the task too.
	for _, r := range s.data.Runs {
		if !r.State.Terminal() && !r.Sent {
			text.WriteString("\n\n" + r.writer() + ": " + r.Message.Text)
		}
	}
	s.continueWith(primary, text.String())
	for _, r := range s.data.Runs {
		if r != primary && !r.State.Terminal() {
			r.Follows = primary.ID
			r.State.Execution = "waiting"
			r.Sent = true
			r.Turn = ""
		}
	}
	s.data.Background = 0
}
func (s *session) move(f *enginebridge.Error) bool {
	if s.data.Picked == nil {
		return false
	}
	turn := s.currentTurn
	leader := func() *run {
		for _, r := range s.data.Runs {
			if !r.State.Terminal() && r.Sent && (r.Turn == turn || turn == "") {
				return r
			}
		}
		return nil
	}
	primary := leader()
	if primary == nil {
		return false
	}
	s.turnLive = false
	s.currentTurn = ""
	s.pendingEnd = nil
	s.release()
	old := s.data.Picked.Account.ID
	until := f.ResetsAt
	if until.IsZero() {
		until = s.resetAt()
	}
	s.engine.Backend.RanOut(old, s.data.Picked.Model, until)
	if s.data.Choice.Account != "" {
		request := s.data.Choice
		request.Tried = append(append([]string{}, primary.Tried...), old)
		_, err := s.pick(request)
		s.stopRuns()
		if primary = leader(); primary == nil || s.life.Err() != nil {
			return true
		}
		if err != nil {
			reason := safeFailure(err)
			reason.Code = driver.QuotaUsedUp
			reason.Message = f.Message + " " + reason.Message
			f = reason
		}
		s.quotaFailure(primary, f, until)
		return true
	}
	primary.Tried = append(primary.Tried, old)
	request := s.data.Choice
	request.Tried = primary.Tried
	next, err := s.pick(request)
	s.stopRuns()
	if primary = leader(); primary == nil || s.life.Err() != nil {
		return true
	}
	if err != nil {
		problem := safeFailure(err)
		problem.ResetsAt = until
		if problem.Code != driver.QuotaUsedUp {
			problem.Code = driver.QuotaUsedUp
			problem.Message = f.Message + " " + problem.Message
		}
		s.quotaFailure(primary, problem, until)
		return true
	}
	s.closeConnection()
	if primary = leader(); primary == nil {
		return true
	}
	s.data.SessionID = ""
	s.data.Picked = &next
	s.handover(primary, fmt.Sprintf("The account %s reached its quota. Kami moved this task to %s.", old, next.Account.Name))
	for _, r := range s.data.Runs {
		if !r.State.Terminal() {
			r.Tried = append([]string{}, primary.Tried...)
			s.broadcast(r.ID, enginebridge.LiveEvent{Type: "notice", Text: "Continuing on another agent account."})
		}
	}
	_ = s.save("account.moved", true)
	s.schedule()
	return true
}
func (s *session) quotaFailure(primary *run, f *enginebridge.Error, until time.Time) {
	copy := *f
	copy.ResetsAt = until
	for _, r := range s.data.Runs {
		if !r.State.Terminal() && r.Sent {
			s.finish(r, "failed", &copy)
		}
	}
	_ = s.save("quota.failed", true)
}
func (s *session) resetAt() time.Time { return s.data.ResetAt }
