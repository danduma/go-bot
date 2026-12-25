package cliagent

import (
	"strings"
	"testing"

	"kami/enginebridge"
)

// Stop the loops so tests can place an answer exactly between admission and
// delivery. Reloading uses the real journal, with a fresh session lifetime.
func stageQueuedAnswer(t *testing.T, e *Engine) (*session, enginebridge.RunRef, enginebridge.RunRef, string) {
	t.Helper()
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	s.end()
	<-s.done
	<-s.noticeDone
	s, err = e.load(s.ref.Handle)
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
	e.mu.Lock()
	e.sessions[s.ref.Handle] = s
	e.mu.Unlock()
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent, r.Turn = true, "turn-one"
	r.State.Context, r.State.Execution = "applied", "waiting"
	s.data.SessionID = "fixture"
	message := r.Message.ID
	s.mu.Unlock()
	if err := e.Ask(t.Context(), ref, enginebridge.Interaction{ID: "choice", Title: "Choice?"}); err != nil {
		t.Fatal(err)
	}
	answer := enginebridge.InteractionAnswer{ID: "choice", Answers: map[string][]string{"choice": {"yes"}}}
	if err := e.AnswerQuestion(t.Context(), ref, answer); err != nil {
		t.Fatal(err)
	}
	return s, ref, s.runRef(s.data.Runs[1]), message
}

func TestQueuedAnswerRestartDoesNotCompleteFromOldHistory(t *testing.T) {
	e, backend := testEngine(t, t.TempDir())
	s, ref, answerRef, message := stageQueuedAnswer(t, e)
	answer := enginebridge.InteractionAnswer{ID: "choice", Answers: map[string][]string{"choice": {"yes"}}}
	tail := strings.ReplaceAll(startTurn(renderText(inputAnswer(answer)), endTurn), `"id":3`, `"id":4`)
	tail = strings.ReplaceAll(tail, "turn-one", "turn-two")
	tail = strings.ReplaceAll(tail, "Done.", "Answered.")
	backend.recordings = []string{historyFixture(t, message, "completed", "", tail)}
	// Crash after the answer admission row, before any Send. The completed
	// history belongs to the question turn, not the answer's continuation.
	s.end()
	s.shutdown()
	loaded, err := e.load(s.ref.Handle)
	if err != nil {
		t.Fatal(err)
	}
	s = loaded
	t.Cleanup(func() {
		s.end()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.closeConnection()
		s.release()
	})
	e.mu.Lock()
	e.sessions[s.ref.Handle] = s
	e.mu.Unlock()
	s.mu.Lock()
	err = s.restore()
	s.recover = false
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if state, err := s.Inspect(t.Context(), ref); err != nil || state.Execution != "waiting" || state.ResultAvailable {
		t.Fatalf("old history completed the task before answer delivery: %+v %v", state, err)
	}
	if _, err := s.Result(t.Context(), ref); enginebridge.Code(err) != "result_unavailable" {
		t.Fatalf("premature result: %v", err)
	}
	e.mu.Lock()
	e.pause = false
	e.dispatch()
	e.mu.Unlock()
	e.start(s)
	s.nudge()
	if state := await(t, s, answerRef); state.Execution != "completed" || state.Context != "applied" {
		t.Fatalf("answer delivery: %+v", state)
	}
	if state := await(t, s, ref); state.Execution != "completed" {
		t.Fatalf("original task: %+v", state)
	}
	result, err := s.Result(t.Context(), ref)
	if err != nil || result.ID != "turn-two" || len(result.Content) != 1 || result.Content[0].Text != "Answered." {
		t.Fatalf("original task lost the continuation: %+v %v", result, err)
	}
}

func TestQueuedAnswerSendFailureFailsWaitingTask(t *testing.T) {
	e, backend := testEngine(t, t.TempDir())
	s, ref, answerRef, _ := stageQueuedAnswer(t, e)
	backend.recordings = []string{fixture(t, "")}
	s.mu.Lock()
	s.recover = false
	s.data.SessionID = ""
	err := s.open(s.data.Runs[1])
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	// A real closed driver connection rejects Send synchronously. Drive directly
	// so the exit event cannot recover the connection before this delivery.
	if err := s.conn.Close(); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.pause = false
	e.dispatch()
	e.mu.Unlock()
	s.mu.Lock()
	s.drive()
	s.mu.Unlock()
	answerState, err := s.Inspect(t.Context(), answerRef)
	if err != nil || answerState.Execution != "failed" || answerState.Failure == nil {
		t.Fatalf("answer send failure: %+v %v", answerState, err)
	}
	state, err := s.Inspect(t.Context(), ref)
	if err != nil || state.Execution != "failed" || state.Failure == nil || state.Failure.Code != answerState.Failure.Code || state.Failure.Message != answerState.Failure.Message {
		t.Fatalf("task stranded after failed answer delivery: %+v %v", state, err)
	}
	loaded, err := e.load(s.ref.Handle)
	if err != nil {
		t.Fatal(err)
	}
	defer loaded.end()
	if state, err := loaded.Inspect(t.Context(), ref); err != nil || state.Execution != "failed" {
		t.Fatalf("failure was not durable: %+v %v", state, err)
	}
}
