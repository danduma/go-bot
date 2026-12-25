package cliagent

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
)

func TestStartedAnswerRecoveryUsesContinuationHistory(t *testing.T) {
	for _, status := range []string{"completed", "failed", "inProgress"} {
		t.Run(status, func(t *testing.T) {
			e, backend := testEngine(t, t.TempDir())
			s, ref, answerRef, message := stageQueuedAnswer(t, e)
			if state, err := s.Inspect(t.Context(), answerRef); err != nil || state.Execution != "queued" {
				t.Fatalf("answer admission: %+v %v", state, err)
			}
			answer := enginebridge.InteractionAnswer{ID: "choice", Answers: map[string][]string{"choice": {"yes"}}}
			// Use the real driver to send the admitted answer and link both runs to
			// its new turn, then stop before the completion event reaches the Host.
			backend.recordings = []string{fixture(t, strings.ReplaceAll(startTurn(renderText(inputAnswer(answer)), ""), "turn-one", "turn-two"))}
			s.mu.Lock()
			s.recover = false
			s.data.SessionID = ""
			s.mu.Unlock()
			e.mu.Lock()
			e.pause = false
			e.dispatch()
			e.mu.Unlock()
			s.mu.Lock()
			s.drive()
			conn := s.conn
			s.mu.Unlock()
			if conn == nil {
				t.Fatal("answer did not open a connection")
			}
			deadline := time.After(2 * time.Second)
		applied:
			for {
				select {
				case ev, ok := <-conn.Events():
					if !ok {
						t.Fatal("CLI exited before applying the answer")
					}
					s.mu.Lock()
					s.event(ev)
					s.mu.Unlock()
					if ev.Kind == driver.Applied && ev.MessageID == answerRef.Handle {
						break applied
					}
				case <-deadline:
					t.Fatal("answer did not start its continuation")
				}
			}
			for _, runRef := range []enginebridge.RunRef{ref, answerRef} {
				r, err := s.find(runRef)
				if err != nil || r.Turn != "turn-two" || r.State.Execution != "running" || r.State.ResultAvailable {
					t.Fatalf("started continuation: %+v %v", r, err)
				}
			}
			s.end()
			s.shutdown()
			loaded, err := e.load(s.ref.Handle)
			if err != nil {
				t.Fatal(err)
			}
			defer loaded.end()
			defer func() {
				loaded.mu.Lock()
				defer loaded.mu.Unlock()
				loaded.closeConnection()
				loaded.release()
			}()
			// History contains the older completed question turn first. It must
			// never settle a run already linked to the answer's continuation.
			path := historyFixture(t, message, "completed", "", "")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			second := fmt.Sprintf(`},{"id":"turn-two","status":%q,"items":[{"type":"userMessage","clientId":%q,"content":[]},{"type":"agentMessage","text":"Answered."}]}]}}}`, status, answerRef.Handle)
			history := strings.Replace(string(data), `}]}}}`, second, 1)
			if history == string(data) {
				t.Fatal("history fixture did not include the continuation")
			}
			if err := os.WriteFile(path, []byte(history), 0600); err != nil {
				t.Fatal(err)
			}
			backend.recordings = append(backend.recordings, path)
			loaded.mu.Lock()
			err = loaded.restore()
			loaded.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			// Inspect a second journal load as well, so recovery's result and
			// notice are checked as durable state, not only a live projection.
			durable, err := e.load(loaded.ref.Handle)
			if err != nil {
				t.Fatal(err)
			}
			defer durable.end()
			for _, recovered := range []*session{loaded, durable} {
				for _, runRef := range []enginebridge.RunRef{ref, answerRef} {
					state, err := recovered.Inspect(t.Context(), runRef)
					if err != nil {
						t.Fatal(err)
					}
					switch status {
					case "completed":
						result, err := recovered.Result(t.Context(), runRef)
						if state.Execution != "completed" || err != nil || result.ID != "turn-two" || len(result.Content) != 1 || result.Content[0].Text != "Answered." {
							t.Fatalf("recovered continuation: %+v %+v %v", state, result, err)
						}
					case "failed":
						if state.Execution != "failed" || state.Failure == nil || state.Failure.Code != driver.ExecutionFailed || state.ResultAvailable {
							t.Fatalf("recovered continuation failure: %+v", state)
						}
					case "inProgress":
						if state.Terminal() || state.ResultAvailable {
							t.Fatalf("interrupted continuation completed from old history: %+v", state)
						}
						r, err := recovered.find(runRef)
						if err != nil {
							t.Fatal(err)
						}
						if runRef == ref {
							if state.Execution != "queued" || !r.RecoveryMessage || r.Sent || r.Message.ID == message || r.Message.Text != "Kami restarted. Check what is already done, then continue." {
								t.Fatalf("interrupted task did not queue a recovery: %+v", r)
							}
						} else if state.Execution != "waiting" || r.Follows != ref.Handle || r.Turn != "" {
							t.Fatalf("answer did not follow the recovery: %+v", r)
						}
					}
					results := 0
					for _, n := range recovered.data.Notices {
						if n.Notice.Run == runRef && n.Notice.Question == nil {
							results++
							if n.Notice.Output != nil && n.Notice.Output.ID != "turn-two" {
								t.Fatalf("stale result notice: %+v", n)
							}
						}
					}
					want := 1
					if status == "inProgress" {
						want = 0
					}
					if results != want {
						t.Fatalf("result notices = %d, want %d", results, want)
					}
				}
			}
		})
	}
}

func TestQueuedAnswerOpenFailureFailsWaitingTask(t *testing.T) {
	e, backend := testEngine(t, t.TempDir())
	s, ref, answerRef, _ := stageQueuedAnswer(t, e)
	// No recording is available: the existing fixture backend's Open returns
	// an error before Send, as a CLI that cannot start would.
	s.mu.Lock()
	s.recover = false
	s.mu.Unlock()
	e.mu.Lock()
	e.pause = false
	e.dispatch()
	e.mu.Unlock()
	s.mu.Lock()
	s.drive()
	s.mu.Unlock()
	backend.mu.Lock()
	opened := backend.opened
	backend.mu.Unlock()
	if opened != 1 {
		t.Fatalf("Open calls = %d, want 1", opened)
	}
	answerState, err := s.Inspect(t.Context(), answerRef)
	if err != nil || answerState.Execution != "failed" || answerState.Failure == nil || answerState.Failure.Rejected {
		t.Fatalf("answer open failure: %+v %v", answerState, err)
	}
	loaded, err := e.load(s.ref.Handle)
	if err != nil {
		t.Fatal(err)
	}
	defer loaded.end()
	for _, failed := range []*session{s, loaded} {
		state, err := failed.Inspect(t.Context(), ref)
		if err != nil || state.Execution != "failed" || state.ResultAvailable || state.Failure == nil || state.Failure.Code != answerState.Failure.Code || state.Failure.Message != answerState.Failure.Message {
			t.Fatalf("task stranded after failed answer open: %+v %v", state, err)
		}
	}
}
