package cliagent

import (
	"context"
	"slices"
	"time"

	"kami/enginebridge"
	"kami/harness/clock"
)

// TaskOver is the code of a message or helper that came after its task had ended.
const TaskOver = "task_over"

// Peer says which agent wrote a message, and what it said without its envelope.
type Peer struct {
	Kind string    `json:"kind"` // start, message or result
	From string    `json:"from"` // its id
	Name string    `json:"name"`
	Task string    `json:"task"` // the task that it works in
	To   string    `json:"to"`   // the id of the session that gets it
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// Relay is a message from one agent to another.
type Relay struct {
	ID    string // a UUID; the same one is taken only once, also after a restart
	Peer  Peer
	Input enginebridge.Input
	Joins bool // the running turn; otherwise it is the next one
	Open  bool // refuse it when the session has no unfinished work
	// Ended is the helper whose work is over with this message. One journal row has both, so
	// its orchestrator can neither finish without the result nor wait for it twice.
	Ended string
}

// Relay returns once the message is in the journal.
func (e *Engine) Relay(ctx context.Context, ref enginebridge.SessionRef, m Relay) error {
	raw, err := e.Resume(ctx, ref)
	if err != nil {
		return err
	}
	s := raw.(*session)
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.data.Runs, func(r *run) bool { return r.ID == m.ID }) {
		return nil
	}
	if m.Open && !s.wanted() {
		return enginebridge.NewError(TaskOver, "the task of this agent is over")
	}
	before := s.data.Helpers
	s.data.Helpers = slices.DeleteFunc(slices.Clone(before), func(id string) bool { return id == m.Ended })
	if _, err := s.admitFrom(ctx, m.Input, m.Joins, &m); err != nil {
		s.data.Helpers = before
		return err
	}
	return nil
}

// HelperWorks keeps the orchestrator's work open until HelperRests, or until a Relay says
// that the helper has ended.
func (e *Engine) HelperWorks(ctx context.Context, lead enginebridge.SessionRef, helper string) error {
	raw, err := e.Resume(ctx, lead)
	if err != nil {
		return err
	}
	s := raw.(*session)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.wanted() || s.deleted || e.stopping() {
		return enginebridge.NewError(TaskOver, "the task of this helper is over")
	}
	if slices.Contains(s.data.Helpers, helper) {
		return nil
	}
	before := s.data.Helpers
	s.data.Helpers = append(slices.Clone(before), helper)
	if err := s.save("helper.works", true); err != nil {
		s.data.Helpers = before
		return err
	}
	return nil
}

// HelperRests is for a helper that ends without a message. Work that only waited for it is
// finished then.
func (e *Engine) HelperRests(ctx context.Context, lead enginebridge.SessionRef, helper string) error {
	raw, err := e.Resume(ctx, lead)
	if err != nil {
		return err
	}
	s := raw.(*session)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.data.Helpers, helper) {
		return nil
	}
	s.data.Helpers = slices.DeleteFunc(slices.Clone(s.data.Helpers), func(id string) bool { return id == helper })
	// After a restart the CLI can know of a later answer, so restore ends the work then.
	if !s.recover && !s.turnLive && s.data.Background == 0 && !s.pausedByTask() {
		for _, r := range s.data.Runs {
			if r.State.Execution == "waiting" {
				s.finish(r, "completed", nil)
			}
		}
	}
	return s.save("helper.rests", true)
}

// Rest closes the CLI of a session as soon as its turn has ended, with the commands that it
// left running. The next message opens it again.
func (e *Engine) Rest(ctx context.Context, ref enginebridge.SessionRef) error {
	raw, err := e.Resume(ctx, ref)
	if err != nil {
		return err
	}
	s := raw.(*session)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rest = true
	s.nudge()
	return nil
}

// resting closes the CLI if Rest asked for it. New messages wait while it is true, because
// one that joined the stopped turn would end with it.
func (s *session) resting() bool {
	if !s.rest {
		return false
	}
	if s.conn != nil && s.turnLive {
		return true
	}
	s.rest = false
	if s.conn != nil {
		s.data.Background = 0
		s.closeConnection()
		_ = s.save("rested", true)
	}
	return false
}

// pausedByTask tells whether something else than a background command will continue the work.
func (s *session) pausedByTask() bool {
	return len(s.data.Questions) > 0 || len(s.data.Helpers) > 0 || s.hasQueuedSteer()
}

// continues tells whether a message belongs to the work that goes on in the session, and is
// not a new request.
func (r *run) continues() bool { return r.Steer || r.Peer != nil }

// writer names who wrote the message of a run, for Kami's record of the conversation.
func (r *run) writer() string {
	if r.Peer != nil && !r.RecoveryMessage {
		return "Agent " + r.Peer.Name
	}
	return "User"
}

func (s *session) relayed(r *run, outcome string) {
	if r.Peer != nil && s.engine.Relayed != nil {
		s.engine.Relayed(*r.Peer, outcome)
	}
}

// toldElsewhere tells whether other work says what comes of a message from an agent. Such a
// message shares a turn with the work that it is for, which has one outcome.
func (s *session) toldElsewhere(r *run) bool {
	if r.Peer == nil {
		return false
	}
	told := func(o *run) bool {
		return slices.ContainsFunc(s.data.Notices, func(n noticeState) bool { return n.Notice.ID == resultNotice(o) })
	}
	for _, o := range s.data.Runs {
		switch {
		case o == r:
		case !o.State.Terminal():
			if r.Turn == "" && o.Follows != r.ID {
				return true
			}
		case r.Turn != "" && o.Turn == r.Turn, r.Follows != "" && o.ID == r.Follows:
			if told(o) {
				return true
			}
		}
	}
	return false
}

func resultNotice(r *run) string { return "task:" + r.ID + ":result" }

func newPeer(m *Relay, to string) *Peer {
	peer := m.Peer
	peer.To, peer.At = to, clock.Now().UTC()
	return &peer
}
