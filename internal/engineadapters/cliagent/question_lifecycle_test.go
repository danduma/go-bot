package cliagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
)

func receiveQuestionNotice(t *testing.T, notices <-chan Notice) Notice {
	t.Helper()
	select {
	case n := <-notices:
		if n.Question == nil {
			t.Fatalf("expected question: %+v", n)
		}
		return n
	case <-time.After(2 * time.Second):
		t.Fatal("question did not wake parent while turn was live")
		return Notice{}
	}
}

func TestQuestionNoticesWhileDriverSendIsBlocked(t *testing.T) {
	notices := make(chan Notice, 4)
	b := &slowBackend{fixtureBackend: &fixtureBackend{t: t, recordings: []string{fixture(t, "")}}, hold: "process", entered: make(chan struct{}, 1), given: make(chan struct{})}
	e, err := Open(t.Context(), Options{Root: t.TempDir(), Backend: b, Notify: func(_ context.Context, n Notice) error { notices <- n; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Parent: "parent", Scope: "application:one"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-b.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("Send did not begin")
	}
	for _, id := range []string{"one", "two"} {
		if err := e.Ask(t.Context(), ref, enginebridge.Interaction{ID: id, Title: id}); err != nil {
			t.Fatal(err)
		}
	}
	first, second := receiveQuestionNotice(t, notices), receiveQuestionNotice(t, notices)
	if first.ID == second.ID || first.Question.ID == second.Question.ID || first.Parent != "parent" || second.Parent != "parent" {
		t.Fatalf("notices: %+v %+v", first, second)
	}
	if err := s.Cancel(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	if questions, err := e.Questions(t.Context(), ref); err != nil || len(questions) != 0 {
		t.Fatalf("stop: %+v %v", questions, err)
	}
}

func TestUnacceptedQuestionNoticeSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	attempted := make(chan Notice, 16)
	e, err := Open(t.Context(), Options{Root: root, Backend: &fixtureBackend{t: t}, Notify: func(_ context.Context, n Notice) error { attempted <- n; return errors.New("parent unavailable") }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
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
	message := r.Message.ID
	s.mu.Unlock()
	if err := e.Ask(t.Context(), ref, enginebridge.Interaction{ID: "one", Title: "Question"}); err != nil {
		t.Fatal(err)
	}
	first := receiveQuestionNotice(t, attempted)
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	delivered := make(chan Notice, 2)
	restarted, err := Open(t.Context(), Options{Root: root, Backend: &fixtureBackend{t: t, recordings: []string{historyFixture(t, message, "completed", "", "")}}, Notify: func(_ context.Context, n Notice) error { delivered <- n; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close(context.Background()) })
	second := receiveQuestionNotice(t, delivered)
	if second.ID != first.ID || second.Question.ID != first.Question.ID {
		t.Fatalf("notice identity changed: %+v %+v", first, second)
	}
}

func TestAnswerClosesQuestionInAdmissionJournalRow(t *testing.T) {
	for _, timing := range []string{"before_end", "at_end", "after_end"} {
		t.Run(timing, func(t *testing.T) {
			e, _ := testEngine(t, t.TempDir())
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
			defer s.end()
			e.mu.Lock()
			e.sessions[s.ref.Handle] = s
			e.mu.Unlock()
			s.mu.Lock()
			r, _ := s.find(ref)
			r.Sent, r.Turn = true, "turn-one"
			r.State.Execution = "running"
			s.turnLive, s.currentTurn = true, "turn-one"
			s.mu.Unlock()
			if err := e.Ask(t.Context(), ref, enginebridge.Interaction{ID: "one", Title: "Question"}); err != nil {
				t.Fatal(err)
			}
			if timing == "after_end" {
				s.mu.Lock()
				s.endTurn(driver.Event{TurnID: "turn-one", Outcome: driver.Completed})
				s.mu.Unlock()
			}
			if timing == "at_end" {
				s.mu.Lock()
				s.pendingEnd = &driver.Event{TurnID: "turn-one", Outcome: driver.Completed}
				s.mu.Unlock()
			}
			if err := e.AnswerQuestion(t.Context(), ref, enginebridge.InteractionAnswer{ID: "one", Answers: map[string][]string{"one": {"yes"}}}); err != nil {
				t.Fatal(err)
			}
			if timing == "at_end" {
				s.mu.Lock()
				ended := *s.pendingEnd
				s.pendingEnd = nil
				s.endTurn(ended)
				// The rest of the driver's completion batch can report no background work.
				s.event(driver.Event{Kind: driver.Background, Running: 0})
				s.mu.Unlock()
				if state, err := s.Inspect(t.Context(), ref); err != nil || state.Execution != "waiting" || state.ResultAvailable {
					t.Errorf("settlement lost task waiting for queued answer: %+v %v", state, err)
				}
				if identity, err := e.ResolveToolSession(t.Context(), s.data.Token); err != nil || identity.Run != ref {
					t.Errorf("queued answer replaced task identity: %+v %v", identity, err)
				}
			}
			// Loading the real journal inspects the durable admission, independently of
			// the live projection. The answer and closed question must appear together.
			journal, err := os.ReadFile(filepath.Join(s.folder(), "journal.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range bytes.Split(bytes.TrimSpace(journal), []byte{'\n'}) {
				var row record
				if err := json.Unmarshal(line, &row); err != nil {
					t.Fatal(err)
				}
				if len(row.State.Runs) == 2 && len(row.State.Questions) != 0 {
					t.Fatal("answer admitted with its question still open")
				}
			}
			loaded, err := e.load(s.ref.Handle)
			if err != nil {
				t.Fatal(err)
			}
			defer loaded.end()
			if len(loaded.data.Questions) != 0 || len(loaded.data.Runs) != 2 || !loaded.data.Runs[1].Steer {
				t.Fatalf("answer journal: %+v", loaded.data)
			}
			if err := s.Cancel(t.Context(), ref); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			pending := s.data.Runs[1]
			if pending.State.Execution != "cancelled" || pending.Sent || r.State.Execution != "cancelled" {
				t.Error("stop did not cancel task and its unsent answer")
			}
			s.mu.Unlock()
			if _, err := e.ResolveToolSession(t.Context(), s.data.Token); err == nil {
				t.Error("stopped task still resolved")
			}
		})
	}
}

func TestQueuedQuestionAnswerContinuesSettledRun(t *testing.T) {
	answer := enginebridge.InteractionAnswer{ID: "choice", Answers: map[string][]string{"choice": {"yes"}}}
	continuation := strings.ReplaceAll(startTurn(renderText(inputAnswer(answer)), endTurn), "turn-one", "turn-two")
	continuation = strings.ReplaceAll(continuation, "Done.", "Answered.")
	e, _ := testEngine(t, t.TempDir(), fixture(t, continuation))
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	// Hold the event loop at the exact point between the completion event and
	// settlement, without racing the ten-millisecond coalescing timer.
	s.end()
	<-s.done
	<-s.noticeDone
	s, err = e.load(s.ref.Handle)
	if err != nil {
		t.Fatal(err)
	}
	defer s.end()
	e.mu.Lock()
	e.sessions[s.ref.Handle] = s
	e.mu.Unlock()
	s.mu.Lock()
	r, _ := s.find(ref)
	r.Sent, r.Turn = true, "turn-one"
	r.State.Context, r.State.Execution = "applied", "running"
	s.turnLive, s.currentTurn = true, "turn-one"
	s.mu.Unlock()
	if err := e.Ask(t.Context(), ref, enginebridge.Interaction{ID: answer.ID, Title: "Choice?"}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.event(driver.Event{Kind: driver.TurnEnded, TurnID: "turn-one", Outcome: driver.Completed})
	s.mu.Unlock()
	if err := e.AnswerQuestion(t.Context(), ref, answer); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	ended := *s.pendingEnd
	s.pendingEnd = nil
	s.endTurn(ended)
	answerRef := s.runRef(s.data.Runs[1])
	s.mu.Unlock()
	if state, err := s.Inspect(t.Context(), ref); err != nil || state.Execution != "waiting" || state.ResultAvailable {
		t.Fatalf("task completed before answer delivery: %+v %v", state, err)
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
		t.Fatalf("continued task: %+v", state)
	}
	result, err := s.Result(t.Context(), ref)
	if err != nil || result.ID != "turn-two" || len(result.Content) != 1 || result.Content[0].Text != "Answered." {
		t.Fatalf("original task did not receive continuation result: %+v %v", result, err)
	}
}

func TestQuestionAnswerReachesLiveAndWaitingCLI(t *testing.T) {
	for _, waiting := range []bool{false, true} {
		t.Run(fmt.Sprintf("waiting_%v", waiting), func(t *testing.T) {
			answer := enginebridge.InteractionAnswer{ID: "choice", Answers: map[string][]string{"choice": {"yes"}}}
			var tail string
			if waiting {
				tail = `{"after":500}
` + endTurn + fmt.Sprintf(`{"in":{"id":4,"jsonrpc":"2.0","method":"turn/start","params":{"clientUserMessageId":"$answer","input":[{"type":"text","text":%q,"text_elements":[]}],"threadId":"fixture"}}}
{"out":{"id":4,"result":{"turn":{"id":"turn-two"}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"turn-two"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-two","item":{"type":"userMessage","id":"answer-user","clientId":"$answer"}}}}
`, renderText(inputAnswer(answer))) + strings.ReplaceAll(endTurn, "turn-one", "turn-two")
			} else {
				tail = fmt.Sprintf(`{"in":{"id":4,"jsonrpc":"2.0","method":"turn/steer","params":{"clientUserMessageId":"$answer","expectedTurnId":"turn-one","input":[{"type":"text","text":%q,"text_elements":[]}],"threadId":"fixture"}}}
{"out":{"id":4,"result":{"turnId":"turn-one"}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-one","item":{"type":"userMessage","id":"answer-user","clientId":"$answer"}}}}
`, renderText(inputAnswer(answer))) + endTurn
			}
			e, _ := testEngine(t, t.TempDir(), fixture(t, startTurn(renderText(input("work")), tail)))
			s := newSession(t, e).(*session)
			ref, err := s.Submit(t.Context(), input("work"))
			if err != nil {
				t.Fatal(err)
			}
			waitApplied(t, s, ref)
			if err := e.Ask(t.Context(), ref, enginebridge.Interaction{ID: answer.ID, Title: "Choice?"}); err != nil {
				t.Fatal(err)
			}
			if waiting {
				deadline := time.After(2 * time.Second)
				for {
					state, err := s.Inspect(t.Context(), ref)
					if err != nil {
						t.Fatal(err)
					}
					if state.Execution == "waiting" {
						break
					}
					select {
					case <-deadline:
						t.Fatal("turn did not wait for answer")
					case <-time.After(time.Millisecond):
					}
				}
			}
			if err := e.AnswerQuestion(t.Context(), ref, answer); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			answerRun := s.runRef(s.data.Runs[len(s.data.Runs)-1])
			s.mu.Unlock()
			if state := await(t, s, answerRun); state.Execution != "completed" || state.Context != "applied" {
				t.Fatalf("answer: %+v", state)
			}
			if state := await(t, s, ref); state.Execution != "completed" {
				t.Fatalf("task: %+v", state)
			}
			if questions, err := e.Questions(t.Context(), ref); err != nil || len(questions) != 0 {
				t.Fatalf("questions: %+v %v", questions, err)
			}
		})
	}
}
