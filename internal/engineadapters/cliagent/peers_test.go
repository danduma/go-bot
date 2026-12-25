package cliagent

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
)

func TestWaitingForAHelperSurvivesRepeatedRestarts(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.HelperWorks(t.Context(), ref.Session, "helper"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent, r.Turn = true, "turn-one"
	r.State.Context, r.State.Execution = "applied", "waiting"
	s.data.SessionID = "fixture"
	message := r.Message.ID
	err = s.save("waiting", true)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	for restart := range 3 {
		if err := e.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		e, _ = testEngine(t, root, historyFixture(t, message, "completed", "", ""))
		raw, err := e.Resume(t.Context(), ref.Session)
		if err != nil {
			t.Fatal(err)
		}
		s = raw.(*session)
		eventually(t, "it has recovered", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.recover && s.conn != nil })
		if state, err := s.Inspect(t.Context(), ref); err != nil || state.Execution != "waiting" {
			t.Fatalf("restart %d: %+v, %v", restart, state, err)
		}
	}
	// The helper went away without a word, so nothing is left to wait for.
	if err := e.HelperRests(t.Context(), ref.Session, "helper"); err != nil {
		t.Fatal(err)
	}
	if state, err := s.Inspect(t.Context(), ref); err != nil || state.Execution != "completed" {
		t.Fatal(state, err)
	}
	if err := e.HelperWorks(t.Context(), ref.Session, "helper"); enginebridge.Code(err) != TaskOver {
		t.Fatal(err)
	}
}

func TestARelayedMessageIsTakenOnce(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	e.pause = true
	s := newSession(t, e).(*session)
	m := Relay{ID: uuid.NewString(), Peer: Peer{Kind: "result", From: "helper", Name: "Part"}, Input: input("done"), Open: true}
	if err := e.Relay(t.Context(), s.ref, m); enginebridge.Code(err) != TaskOver {
		t.Fatalf("a session without work took a message: %v", err)
	}
	if _, err := s.Submit(t.Context(), input("work")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := e.Relay(t.Context(), s.ref, m); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	loaded, err := e.load(s.ref.Handle)
	count := len(s.data.Runs)
	s.mu.Unlock()
	if err != nil || count != 2 || len(loaded.data.Runs) != 2 || loaded.data.Runs[1].ID != m.ID || loaded.data.Runs[1].Peer.To != s.ref.Handle {
		t.Fatalf("%d messages, saved %+v, %v", count, loaded, err)
	}
}

func TestAMessageThatSharesATurnIsReportedWithIt(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := e.Relay(t.Context(), ref.Session, Relay{ID: uuid.NewString(), Input: input("part"), Open: true}); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.data.Runs[:2] {
		r.Sent, r.Turn, r.State.Context, r.State.Execution, r.At = true, "one", "applied", "running", time.Now()
	}
	// The other message was never sent, and the turn that it waited for has failed.
	s.finish(s.data.Runs[2], "cancelled", nil)
	s.currentTurn = "one"
	s.endTurn(driver.Event{TurnID: "one", Outcome: driver.Failed})
	if len(s.data.Notices) != 1 || s.data.Notices[0].Notice.Run != ref || s.data.Notices[0].Notice.Failure == nil {
		t.Fatalf("one failure was told as %+v", s.data.Notices)
	}
}

// inboxConn has the last message still in the CLI's own queue, as OpenCode tells of one.
type inboxConn struct{ driver.Conn }

func (c inboxConn) History(ctx context.Context) ([]driver.Turn, error) {
	turns, err := c.Conn.History(ctx)
	if err == nil {
		last := &turns[len(turns)-1]
		last.Messages[0].Queued = true
		last.Outcome, last.Final = "", ""
	}
	return turns, err
}

// The Host stops after it has written down that a helper's result was sent. Until it is known
// what became of that message, the answer from before it says nothing about the task.
func TestASentResultIsReconciledBeforeItsOrchestratorEnds(t *testing.T) {
	for _, test := range []struct {
		history, lead, answer string
		corrected             bool // the turn before it, by a message that came after the result
	}{
		{"", "waiting", "", false}, // It never arrived, and is sent again.
		{"completed", "completed", "Whole.", false},
		{"failed", "failed", "", false},
		{"inProgress", "queued", "", false}, // One continuation goes on for both.
		{"queued", "waiting", "", false},    // The CLI has it in its own queue.
		{"", "waiting", "", true},
		{"completed", "completed", "Whole.", true},
		{"failed", "failed", "", true},
		{"inProgress", "queued", "", true},
		{"queued", "waiting", "", true},
	} {
		t.Run(fmt.Sprintf("history %s corrected %t", test.history, test.corrected), func(t *testing.T) {
			e, backend := testEngine(t, t.TempDir())
			e.pause = true
			s := newSession(t, e).(*session)
			ref, err := s.Submit(t.Context(), input("work"))
			if err != nil {
				t.Fatal(err)
			}
			if err := e.HelperWorks(t.Context(), ref.Session, "helper"); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			r, _ := s.find(ref)
			r.Sent, r.Turn, r.Text = true, "turn-one", "Done."
			r.State.Context, r.State.Execution = "applied", "waiting"
			s.data.SessionID = "fixture"
			message := r.Message.ID
			s.mu.Unlock()
			result := uuid.NewString()
			if err := e.Relay(t.Context(), ref.Session, Relay{ID: result, Peer: Peer{Kind: "result", From: "helper"}, Input: input("My part."), Open: true, Ended: "helper"}); err != nil {
				t.Fatal(err)
			}
			var correction enginebridge.DeliveryRef
			if test.corrected {
				if correction, err = s.Deliver(t.Context(), input("Not like that.")); err != nil {
					t.Fatal(err)
				}
			}
			s.mu.Lock()
			for _, r := range s.data.Runs[2:] {
				r.Sent, r.Turn, r.Text = true, "turn-one", "Done."
				r.State.Context, r.State.Execution = "applied", "waiting"
			}
			s.data.Runs[1].Sent, s.data.Runs[1].State.Execution = true, "running"
			err = s.save("sending", true)
			s.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			s.end()
			<-s.done
			<-s.noticeDone

			path := historyFixture(t, message, "completed", "", "")
			if test.history != "" {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				status := strings.Replace(test.history, "queued", "inProgress", 1)
				second := fmt.Sprintf(`},{"id":"turn-two","status":%q,"items":[{"type":"userMessage","clientId":%q,"content":[]},{"type":"agentMessage","text":"Whole."}]}]}}}`, status, result)
				if err := os.WriteFile(path, []byte(strings.Replace(string(data), "}]}}}", second, 1)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			backend.recordings = []string{path}
			s, err = e.load(ref.Session.Handle)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				s.end()
				s.mu.Lock()
				defer s.mu.Unlock()
				s.closeConnection()
				s.release()
			})
			s.mu.Lock()
			defer s.mu.Unlock()
			if test.history == "queued" {
				if err := s.open(s.data.Runs[0]); err != nil {
					t.Fatal(err)
				}
				s.conn.Conn = inboxConn{s.conn.Conn}
			}
			if err := s.restore(); err != nil {
				t.Fatal(err)
			}
			lead, sent := s.data.Runs[0], s.data.Runs[1]
			if lead.State.Execution != test.lead || sent.State.Terminal() != lead.State.Terminal() || sent.Sent != (test.history != "") {
				t.Fatalf("the orchestrator is %+v, the message %+v", lead, sent)
			}
			for _, r := range s.data.Runs[2:] {
				if r.State.Terminal() != lead.State.Terminal() || lead.State.Terminal() && (r.Turn != "turn-two" || r.State.Execution != test.lead) {
					t.Fatalf("the correction is %+v", r)
				}
			}
			if !lead.State.Terminal() {
				// Only one message goes on for all of an interrupted turn.
				if test.history == "inProgress" && (!lead.RecoveryMessage || slices.ContainsFunc(s.data.Runs[1:], func(r *run) bool { return r.Follows != lead.ID })) {
					t.Fatalf("the turn goes on as %+v", s.data.Runs)
				}
				if len(s.data.Notices) != 0 {
					t.Fatalf("told too early: %+v", s.data.Notices)
				}
				return
			}
			// The result is told with the orchestrator. A correction from the chat has its own
			// notice, whose output has the same id, so the chat publishes one reply.
			told := []string{ref.Handle}
			if test.corrected {
				told = append(told, correction.Handle)
			}
			if len(s.data.Notices) != len(told) {
				t.Fatalf("one turn was told as %+v", s.data.Notices)
			}
			for i, n := range s.data.Notices {
				if n.Notice.Run.Handle != told[i] {
					t.Fatalf("one turn was told as %+v", s.data.Notices)
				}
				if out := n.Notice.Output; test.answer != "" && (out == nil || out.ID != "turn-two" || out.Content[0].Text != test.answer) {
					t.Fatalf("the chat was told %+v", out)
				}
			}
		})
	}
}
