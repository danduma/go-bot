package cliagent

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/harness/clock"
	"kami/internal/cliagents/driver"
)

func TestSteerJoinsSameTurnAndCannotBeCancelledAfterSend(t *testing.T) {
	tail := fmt.Sprintf(`{"in":{"id":4,"jsonrpc":"2.0","method":"turn/steer","params":{"clientUserMessageId":"$second","expectedTurnId":"turn-one","input":[{"type":"text","text":%q,"text_elements":[]}],"threadId":"fixture"}}}
{"out":{"id":4,"result":{"turnId":"turn-one"}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-one","item":{"type":"userMessage","id":"user-two","clientId":"$second"}}}}
%s`, renderText(input("correction")), endTurn)
	e, _ := testEngine(t, t.TempDir(), fixture(t, startTurn(renderText(input("work")), tail)))
	s := newSession(t, e)
	first, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	waitApplied(t, s, first)
	d, err := s.(enginebridge.BoundarySession).Deliver(t.Context(), input("correction"))
	if err != nil {
		t.Fatal(err)
	}
	second := enginebridge.RunRef{Session: d.Session, Handle: d.Handle}
	waitApplied(t, s, second)
	if err = s.(enginebridge.BoundarySession).CancelDelivery(t.Context(), d); enginebridge.Code(err) != "already_sent" {
		t.Fatal(err)
	}
	await(t, s, first)
	await(t, s, second)
	a, err := s.Result(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Result(t.Context(), second)
	if err != nil || a.ID != b.ID {
		t.Fatal(a, b, err)
	}
}
func waitApplied(t *testing.T, s enginebridge.Session, r enginebridge.RunRef) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		st, err := s.Inspect(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		if st.Context == "applied" {
			return
		}
		if st.Terminal() {
			t.Fatal(st)
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("message was not applied")
}
func TestTwentyTasksQueueAndReleaseSlots(t *testing.T) {
	path := fixture(t, startTurn(renderText(input("work")), `{"after":40}`+"\n"+endTurn))
	paths := make([]string, 20)
	for i := range paths {
		paths[i] = path
	}
	e, _ := testEngine(t, t.TempDir(), paths...)
	var sessions []enginebridge.Session
	var runs []enginebridge.RunRef
	for range 20 {
		s := newSession(t, e)
		r, err := s.Submit(t.Context(), input("work"))
		if err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, s)
		runs = append(runs, r)
		e.mu.Lock()
		active := e.active
		e.mu.Unlock()
		if active > 6 {
			t.Fatalf("%d active turns", active)
		}
	}
	for i, s := range sessions {
		if st := await(t, s, runs[i]); st.Execution != "completed" {
			t.Fatal(st)
		}
	}
	e.poolMu.Lock()
	count := len(e.pool)
	e.poolMu.Unlock()
	if count > 10 {
		t.Fatalf("%d open CLI conversations", count)
	}
	if active, _ := e.ExtraActivity(); active {
		t.Fatal("finished work kept Host active")
	}
}
func TestQueueIsFIFOAndCancelledTicketsDoNotHoldSlots(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	// No process is needed to verify admission order, which is independent of
	// which CLI starts more quickly once its slot has been granted.
	s := newSession(t, e).(*session)
	a := e.enqueue(s, 3)
	b := e.enqueue(s, 1)
	c := e.enqueue(s, 2)
	e.mu.Lock()
	e.TurnLimit = 1
	e.pause = false
	e.dispatch()
	e.mu.Unlock()
	select {
	case <-b.grant:
	default:
		t.Fatal("oldest item did not start")
	}
	e.release(c)
	e.release(b)
	select {
	case <-a.grant:
	default:
		t.Fatal("cancelled item held the queue")
	}
	e.release(a)
}
func TestWaitingQuestionsReleaseSlotsAndDoNotKeepHostAwake(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Ask(t.Context(), ref, enginebridge.Interaction{ID: "one", Kind: "question", Title: "Need a choice"}); err != nil {
		t.Fatal(err)
	}
	if err = e.Ask(t.Context(), ref, enginebridge.Interaction{ID: "two", Kind: "question", Title: "Need another choice"}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent = true
	r.Turn = "turn-one"
	s.currentTurn = "turn-one"
	s.endTurn(driver.Event{TurnID: "turn-one", Outcome: driver.Completed})
	waiting := r.State.Execution
	s.mu.Unlock()
	if waiting != "waiting" {
		t.Fatal(waiting)
	}
	if active, _ := e.ExtraActivity(); active {
		t.Fatal("question kept host awake")
	}
	questions, err := e.Questions(t.Context(), ref)
	if err != nil || len(questions) != 2 {
		t.Fatal(questions, err)
	}
	if st, err := s.Inspect(t.Context(), ref); err != nil || st.Execution != "waiting" {
		t.Fatal(st, err)
	}
}
func TestBackgroundQuietCompletesAndLeavesProcessIdle(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent = true
	r.Turn = "turn-one"
	s.currentTurn = "turn-one"
	s.data.Background = 1
	s.endTurn(driver.Event{TurnID: "turn-one", Outcome: driver.Completed})
	s.mu.Unlock()
	if active, _ := e.ExtraActivity(); !active {
		t.Fatal("background work was not reported")
	}
	s.mu.Lock()
	r.QuietAt = clock.Now().Add(-10 * time.Minute)
	s.quiet()
	s.mu.Unlock()
	if active, _ := e.ExtraActivity(); active {
		t.Fatal("finished task's server kept host awake")
	}
	out, err := s.Result(t.Context(), ref)
	if err != nil || !strings.Contains(out.Content[0].Text, "still running") {
		t.Fatal(out, err)
	}
}

// A workflow reads the answer as JSON, and everybody else also has to see the engine's note.
func TestEngineNotesStayOutOfTheAnswer(t *testing.T) {
	for _, test := range []struct {
		name, note string
		ends       func(*session, *run)
	}{
		{"quiet", "1 background command(s) are still running.", func(s *session, r *run) {
			r.QuietAt = clock.Now().Add(-10 * time.Minute)
			s.quiet()
		}},
		{"evicted", "Background commands stopped to make room for another CLI process.", func(s *session, _ *run) { s.evict() }},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, _ := testEngine(t, t.TempDir())
			e.pause = true
			s := newSession(t, e).(*session)
			ref, err := s.Submit(t.Context(), input("count"))
			if err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			r, _ := s.find(ref)
			r.Sent, r.Turn, r.Text = true, "turn-one", `{"count":2}`
			s.currentTurn = "turn-one"
			s.data.Background = 1
			s.endTurn(driver.Event{TurnID: "turn-one", Outcome: driver.Completed})
			waiting := r.State.Execution
			test.ends(s, r)
			s.mu.Unlock()
			if waiting != "waiting" {
				t.Fatalf("with a command running it is %s", waiting)
			}
			view, err := e.View(t.Context(), s.ref, 0)
			if err != nil {
				t.Fatal(err)
			}
			got := view.Runs[0]
			if got.Answer != `{"count":2}` || got.Output == nil || got.Output.Content[0].Text != `{"count":2}`+"\n"+test.note {
				t.Fatalf("answer %q, output %+v", got.Answer, got.Output)
			}
		})
	}
}
func TestAttachmentsAreCopiedAndImagesUseProtocol(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	e.Resource = func(_ context.Context, r enginebridge.ResourceRef) (enginebridge.ResourceReader, error) {
		return enginebridge.ResourceReader{Meta: r, Reader: io.NopCloser(strings.NewReader("image bytes"))}, nil
	}
	s := newSession(t, e).(*session)
	in := input("look")
	in.Observations[0].Mentions = []enginebridge.Author{{ID: "bot", Kind: "bot", Label: "Reviewer"}}
	in.Observations[0].Content = append(in.Observations[0].Content, enginebridge.ContentBlock{Type: "image", Resource: &enginebridge.ResourceRef{Handle: "r", Name: "picture.png"}})
	ref, err := s.Submit(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	m := r.Message
	s.mu.Unlock()
	if len(m.Images) != 1 || !strings.Contains(m.Text, m.Images[0]) || !strings.Contains(m.Text, `"label":"Reviewer"`) {
		t.Fatal(m)
	}
	data, err := os.ReadFile(m.Images[0])
	if err != nil || string(data) != "image bytes" || !strings.HasPrefix(m.Images[0], s.folder()) {
		t.Fatal(string(data), err)
	}
}

func TestOldTurnCannotEndCurrentTurnAndRefusedMessageCanRetry(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, _ := s.find(ref)
	r.Sent = true
	r.State.Execution = "running"
	r.Turn = "new"
	s.currentTurn = "new"
	s.turnLive = true
	s.event(driver.Event{Kind: driver.TurnEnded, TurnID: "old", Outcome: driver.Completed})
	if s.pendingEnd != nil || r.State.Terminal() {
		t.Fatal("old event ended current turn")
	}
	s.event(driver.Event{Kind: driver.Refused, MessageID: r.Message.ID})
	if r.Sent || r.State.Execution != "queued" || r.Steer {
		t.Fatal("refused message was not queued as a new turn", r)
	}
}

func TestHelperResultContinuesWaitingOrchestratorBeforePublishing(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	if err = e.HelperWorks(t.Context(), ref.Session, "helper"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent = true
	r.Turn = "first"
	s.currentTurn = "first"
	s.endTurn(driver.Event{TurnID: "first", Outcome: driver.Completed})
	s.mu.Unlock()
	if err = e.Relay(t.Context(), ref.Session, Relay{ID: uuid.NewString(), Input: input("The helper is done."), Open: true, Ended: "helper"}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.State.Execution != "waiting" || len(s.data.Notices) != 0 {
		t.Fatal("orchestrator reported before reading helper result")
	}
	message := s.data.Runs[len(s.data.Runs)-1]
	if message == r || message.Peer == nil || len(s.data.Helpers) != 0 {
		t.Fatalf("the result was not queued together with the end of the helper: %+v", message)
	}
	message.Sent = true
	s.event(driver.Event{Kind: driver.TurnStarted, TurnID: "after-helper"})
	s.event(driver.Event{Kind: driver.Said, TurnID: "after-helper", Text: "Checked the helper's work."})
	s.endTurn(driver.Event{TurnID: "after-helper", Outcome: driver.Completed})
	if len(s.data.Notices) != 1 {
		t.Fatalf("one turn was reported %d times", len(s.data.Notices))
	}
	if r.State.Execution != "completed" || r.Output.ID != "after-helper" || r.Output.Content[0].Text != "Checked the helper's work." {
		t.Fatal(r)
	}
}
