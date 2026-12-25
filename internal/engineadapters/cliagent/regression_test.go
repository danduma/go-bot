package cliagent

import (
	"strings"
	"testing"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
)

func TestNewTurnSettlesPendingCompletionBeforeLinkingRuns(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	first, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Deliver(t.Context(), input("late correction"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, _ := s.find(first)
	b, _ := s.find(enginebridge.RunRef{Session: second.Session, Handle: second.Handle})
	a.Sent, b.Sent = true, true
	a.Turn = "first"
	a.State.Execution, b.State.Execution = "running", "running"
	a.Text = "First result."
	s.turnLive, s.currentTurn = true, "first"
	s.event(driver.Event{Kind: driver.TurnEnded, TurnID: "first", Outcome: driver.Completed})
	if s.pendingEnd == nil {
		t.Fatal("completion was not staged")
	}
	// No timer tick between the ordered events: the late message starts its
	// own turn inside the completion's 10 ms settling window.
	s.event(driver.Event{Kind: driver.TurnStarted, TurnID: "second"})
	if a.State.Execution != "completed" || a.Output.ID != "first" || a.Output.Content[0].Text != "First result." {
		t.Fatalf("older run lost its completion: %+v", a)
	}
	if s.pendingEnd != nil || !s.turnLive || s.currentTurn != "second" || b.Turn != "second" || b.State.Terminal() {
		t.Fatalf("new turn was not linked independently: %+v", b)
	}
	s.event(driver.Event{Kind: driver.Said, TurnID: "second", Text: "Second result."})
	s.event(driver.Event{Kind: driver.TurnEnded, TurnID: "second", Outcome: driver.Completed})
	if s.pendingEnd == nil {
		t.Fatal("new completion was not staged")
	}
	ev := *s.pendingEnd
	s.pendingEnd = nil
	s.endTurn(ev)
	if b.State.Execution != "completed" || b.Output.ID != "second" || b.Output.Content[0].Text != "Second result." || len(s.data.Notices) != 2 {
		t.Fatalf("runs did not publish independent results: %+v", b)
	}
}

func TestCancelledQueuedMessageKeepsStandingContextForNextSend(t *testing.T) {
	for _, cancelDelivery := range []bool{false, true} {
		name := "run"
		if cancelDelivery {
			name = "delivery"
		}
		t.Run(name, func(t *testing.T) {
			text := renderText(input("work"))
			updated := "Updated instructions from Kami:\nSecond\n\n" + text
			third := strings.ReplaceAll(nextTurn(text), `"id":4`, `"id":5`)
			third = strings.ReplaceAll(third, "$next", "$third")
			third = strings.ReplaceAll(third, "turn-two", "turn-three")
			e, b := testEngine(t, t.TempDir(), fixture(t, startTurn(text, endTurn)+nextTurn(updated)+third))
			s := newSession(t, e).(*session)
			first, err := s.Submit(t.Context(), input("work"))
			if err != nil {
				t.Fatal(err)
			}
			if st := await(t, s, first); st.Execution != "completed" {
				t.Fatal(st)
			}
			e.mu.Lock()
			e.pause = true
			e.mu.Unlock()
			if err = s.UpdateContext(t.Context(), enginebridge.SessionContext{Text: "Second"}); err != nil {
				t.Fatal(err)
			}
			dropped, err := s.Deliver(t.Context(), input("cancel me"))
			if err != nil {
				t.Fatal(err)
			}
			// Admit the survivor before cancellation as well: instructions must
			// follow the next actual send, not a particular queue entry.
			next, err := s.Submit(t.Context(), input("work"))
			if err != nil {
				t.Fatal(err)
			}
			if cancelDelivery {
				err = s.CancelDelivery(t.Context(), dropped)
			} else {
				err = s.Cancel(t.Context(), enginebridge.RunRef{Session: dropped.Session, Handle: dropped.Handle})
			}
			if err != nil {
				t.Fatal(err)
			}
			restored, err := e.load(s.ref.Handle)
			if err != nil {
				t.Fatal(err)
			}
			restored.end()
			if !restored.data.ContextPending || restored.data.Context != "Second" {
				t.Fatal("cancelling queued work lost the journaled instructions")
			}
			e.mu.Lock()
			e.pause = false
			e.dispatch()
			e.mu.Unlock()
			s.nudge()
			if st := await(t, s, next); st.Execution != "completed" {
				t.Fatal(st)
			}
			last, err := s.Submit(t.Context(), input("work"))
			if err != nil {
				t.Fatal(err)
			}
			if st := await(t, s, last); st.Execution != "completed" {
				t.Fatal(st)
			}
			b.mu.Lock()
			opened := b.opened
			b.mu.Unlock()
			if opened != 1 {
				t.Fatalf("opened %d processes instead of continuing the session", opened)
			}
		})
	}
}
