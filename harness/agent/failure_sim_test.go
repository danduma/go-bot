//go:build sim

package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"kami/harness/failure"
	"kami/harness/session"
	"kami/internal/testsupport/session"
)

func failuresOf(t *testing.T) func() string {
	var got []string
	receive := func(text string) { got = append(got, text) }
	failure.Receiver.Store(&receive)
	t.Cleanup(func() { failure.Receiver.Store(nil) })
	return func() string {
		all := strings.Join(got, "; ")
		got = nil
		return all
	}
}

type answering func(context.Context) (session.AssistantMessage, error)

func (m answering) Complete(ctx context.Context, _ []Message, _ []ToolSpec) (session.AssistantMessage, error) {
	return m(ctx)
}

func answeringLoop(t *testing.T, model Model) *NativeLoop {
	t.Helper()
	s, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, ID: "one", CreatedAt: 1}, &nativeTestJournal{})
	if err != nil {
		t.Fatal(err)
	}
	loop, err := NewNativeLoop(s, model, "provider", "model", "Help the user.", []Tool{nativePressureSchemaTool{}}, 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	return loop
}

func TestATurnThatNobodyEndedIsAFailure(t *testing.T) {
	failures := failuresOf(t)
	loop := answeringLoop(t, answering(func(ctx context.Context) (session.AssistantMessage, error) {
		<-ctx.Done()
		return session.AssistantMessage{}, ctx.Err()
	}))
	late, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := loop.RunTextTurn(late, "Hello"); err == nil {
		t.Fatal("the turn did not end at its time limit")
	}
	if got := failures(); !strings.Contains(got, "a turn of chat one failed") || !strings.Contains(got, "deadline") {
		t.Errorf("at its time limit: %q", got)
	}
	for name, cause := range map[string]error{"by the owner": ErrNativeUserCancellation, "by a stop": nil} {
		canceled, cancel := context.WithCancelCause(t.Context())
		time.AfterFunc(20*time.Millisecond, func() { cancel(cause) })
		if _, err := loop.RunTextTurn(canceled, "Hello"); err == nil {
			t.Fatalf("the turn was not canceled %s", name)
		}
		if got := failures(); got != "" {
			t.Errorf("canceled %s: %q", name, got)
		}
	}
}

func TestAnAnswerThatIsNoneIsAFailure(t *testing.T) {
	text := session.AssistantMessage{Content: "Done."}
	tool := session.AssistantMessage{ToolCalls: []session.ToolRequest{{ID: "call", Name: nativePressureSchemaTool{}.Spec().Name, Arguments: `{}`}}}
	both := tool
	both.Content = "I will look."
	cut := session.AssistantMessage{Content: "I will", MaxTokens: true}
	for name, c := range map[string]struct {
		answers []session.AssistantMessage
		source  string
		want    string
	}{
		"text":                               {answers: []session.AssistantMessage{text}},
		"nothing":                            {answers: []session.AssistantMessage{{Content: " \n"}}, want: "empty"},
		"a cut-off text":                     {answers: []session.AssistantMessage{cut}, want: "cut off"},
		"a tool and nothing":                 {answers: []session.AssistantMessage{tool, {}}, want: "empty"},
		"words with a tool and nothing":      {answers: []session.AssistantMessage{both, {}}},
		"own work, a tool and nothing":       {answers: []session.AssistantMessage{tool, {}}, source: "proactive-wake"},
		"own work, and nothing at all":       {answers: []session.AssistantMessage{{}}, source: "proactive-wake", want: "empty"},
		"a request that the provider denies": {want: "refused"},
	} {
		t.Run(name, func(t *testing.T) {
			failures := failuresOf(t)
			asked := 0
			loop := answeringLoop(t, answering(func(context.Context) (session.AssistantMessage, error) {
				if asked++; asked > len(c.answers) {
					return session.AssistantMessage{}, errors.New("refused")
				}
				return c.answers[asked-1], nil
			}))
			source := c.source
			if source == "" {
				source = "user"
			}
			message := []byte(`{"id":"m","role":"user","source":{"kind":"` + source + `"},"content":[{"type":"text","text":"Hello"}]}`)
			if _, err := loop.AcceptMessage(t.Context(), message); err != nil {
				t.Fatal(err)
			}
			_, _, _ = loop.RunNext(t.Context())
			if got := failures(); (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
				t.Errorf("%q, want %q", got, c.want)
			}
		})
	}
}

func TestALaterCompactionDoesNotUndoAFailedOne(t *testing.T) {
	failures := failuresOf(t)
	model := &nativePressureModel{failSummary: true}
	loop := answeringLoop(t, model)
	if err := loop.SetContextPressure(500, 32, 64); err != nil {
		t.Fatal(err)
	}
	say := func() {
		t.Helper()
		if _, err := loop.RunTextTurn(t.Context(), "Continue research with the available facts."); err != nil {
			t.Fatal(err)
		}
	}
	for model.summary == 0 {
		say()
	}
	model.failSummary = false
	for failed := model.summary; model.summary == failed; {
		say()
	}
	if got := failures(); !strings.Contains(got, "the compaction of chat one failed: summary provider unavailable") {
		t.Errorf("%q", got)
	}
	say()
	if got := failures(); got != "" {
		t.Errorf("after compactions that worked: %q", got)
	}
}
