package httpapi

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"kami/harness/agent"
	"kami/harness/interaction"
	"kami/harness/session"
)

type discardJournal struct{}

func (discardJournal) Append(context.Context, []sessionformat.Event) error { return nil }
func (discardJournal) Close() error                                        { return nil }

// wakeWorker follows a real Session and real questions.
type wakeWorker struct {
	nativeHTTPWorker
	session   *sessionformat.LiveSession
	questions *interaction.NativeQuestions
}

func (w *wakeWorker) DurableSessionEvents() ([]sessionformat.Event, error) {
	return w.session.DurableEvents(), nil
}
func (w *wakeWorker) DurableEventsAfter(after *uint64, limit int) ([]sessionformat.Event, error) {
	return w.session.DurableEventPage(after, limit), nil
}
func (w *wakeWorker) StreamChanges() (<-chan struct{}, <-chan struct{}) {
	return w.session.Committed(), w.questions.Changed()
}
func (w *wakeWorker) PendingQuestions() ([]interaction.Pending, error) {
	return w.questions.Pending(), nil
}

func TestHostStreamSendsSavedEventsAndQuestionsWithoutWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, CreatedAt: 1, ID: "wake", CWD: "/tmp"}, discardJournal{})
		if err != nil {
			t.Fatal(err)
		}
		worker := &wakeWorker{session: session, questions: interaction.NewNativeQuestions()}
		worker.done = make(chan struct{})
		worker.stream = make(chan agent.NativeAssistantStreamFrame, 32)
		worker.questions.Enable()
		ctx, cancel := context.WithCancel(context.Background())
		var sent []string
		done := make(chan error, 1)
		go func() {
			done <- followHostSession(ctx, worker, nil, true, func(kind string, data any) error {
				switch value := data.(type) {
				case sessionformat.Event:
					kind = value.Type
				case map[string]any:
					if pending, ok := value["questions"].([]interaction.Pending); ok && len(pending) == 0 {
						return nil
					}
				}
				sent = append(sent, kind)
				return nil
			})
		}()
		synctest.Wait()
		sent = nil
		start := time.Now() // the bubble's clock only moves when everything waits

		index := 0
		worker.stream <- agent.NativeAssistantStreamFrame{Type: "start", AttemptID: "a"}
		worker.stream <- agent.NativeAssistantStreamFrame{Type: "chunk", AttemptID: "a", Index: &index, Chunk: agent.ModelStreamChunk{"type": "text-delta", "text": "hi"}}
		if _, err := session.Append(sessionformat.EventInput{Type: "turn/start", Data: json.RawMessage(`{"turn":1}`)}); err != nil {
			t.Fatal(err)
		}
		if err := session.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if want := []string{"assistant-stream", "assistant-stream", "turn/start", "session.cursor"}; !slices.Equal(sent, want) {
			t.Fatalf("after saving = %v, want %v", sent, want)
		}

		sent = nil
		go func() {
			_, _ = worker.questions.Ask(ctx, 1, 1, "call", []interaction.Question{{ID: "q", Question: "Which?", Options: []interaction.Option{{Label: "A"}, {Label: "B"}}}})
		}()
		synctest.Wait()
		if want := []string{"questions.state"}; !slices.Equal(sent, want) {
			t.Fatalf("after asking = %v, want %v", sent, want)
		}
		if waited := time.Since(start); waited != 0 {
			t.Fatalf("the stream waited %v", waited)
		}
		cancel()
		<-done
	})
}
