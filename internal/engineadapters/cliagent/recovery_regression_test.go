package cliagent

import (
	"os"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
)

func TestOwnerQuestionSurvivesRepeatedRestarts(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent, r.Turn = true, "turn-one"
	r.State.Context, r.State.Execution = "applied", "waiting"
	s.data.SessionID = "fixture"
	s.data.Questions = map[string]enginebridge.Interaction{"question": {ID: "question"}}
	message := r.Message.ID
	err = s.save("question.waiting", true)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	for restart := 1; restart <= 3; restart++ {
		e, _ = testEngine(t, root, historyFixture(t, message, "completed", "", ""))
		raw, err := e.Resume(t.Context(), ref.Session)
		if err != nil {
			t.Fatal(err)
		}
		s = raw.(*session)
		deadline := time.Now().Add(5 * time.Second)
		for {
			s.mu.Lock()
			r, _ = s.find(ref)
			recovered := !s.recover
			state, failure := r.State.Execution, r.State.Failure
			questions := len(s.data.Questions)
			s.mu.Unlock()
			if recovered {
				if state != "waiting" || questions != 1 {
					t.Fatalf("restart %d: state=%s questions=%d failure=%+v", restart, state, questions, failure)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("restart %d did not recover", restart)
			}
			time.Sleep(time.Millisecond)
		}
		if err = e.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecoveryHistoryErrorReleasesProcessSlot(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent, r.Turn = true, "turn-one"
	r.State.Execution = "running"
	s.data.SessionID = "fixture"
	message := r.Message.ID
	err = s.save("sent", true)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	path := historyFixture(t, message, "completed", "", "")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	lines[len(lines)-1] = `{"out":{"id":3,"error":{"code":-32000,"message":"history unavailable"}}}`
	if err = os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	e, _ = testEngine(t, root, path, fixture(t, startTurn(renderText(input("next")), endTurn)))
	raw, err := e.Resume(t.Context(), ref.Session)
	if err != nil {
		t.Fatal(err)
	}
	if st := await(t, raw, ref); st.Execution != "failed" {
		t.Fatal(st)
	}
	s = raw.(*session)
	s.mu.Lock()
	connected := s.conn != nil
	s.mu.Unlock()
	e.poolMu.Lock()
	_, reserved := e.pool[s.ref.Handle]
	e.poolMu.Unlock()
	if connected || reserved {
		t.Fatalf("failed recovery kept connection=%v process slot=%v", connected, reserved)
	}
	// A fresh task must be able to use the only process slot.
	e.poolMu.Lock()
	e.ProcessLimit = 1
	e.poolMu.Unlock()
	next := newSession(t, e)
	nextRef, err := next.Submit(t.Context(), input("next"))
	if err != nil {
		t.Fatal(err)
	}
	if st := await(t, next, nextRef); st.Execution != "completed" {
		t.Fatal(st)
	}
}
