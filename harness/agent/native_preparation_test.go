package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"kami/harness/session"
	"kami/internal/modeldata"
)

func preparationLoop(t *testing.T, id string, model Model) (*NativeLoop, *sessionformat.LiveSession) {
	t.Helper()
	live, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, ID: id, CreatedAt: 1}, &nativeTestJournal{})
	if err != nil {
		t.Fatal(err)
	}
	loop, err := NewNativeLoop(live, model, "provider", "model", "prompt", nil, 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	return loop, live
}

func TestFailedPreparationKeepsTheClaimedMessage(t *testing.T) {
	broken := errors.New("plugin callback failed")
	failures := map[string]func(*NativeLoop) func(){
		"before the step": func(loop *NativeLoop) func() {
			loop.SetPreStepHook(func(context.Context) (NativePreStepDecision, error) { return NativePreStepReject, broken })
			return func() { loop.SetPreStepHook(nil) }
		},
		"inside the step": func(loop *NativeLoop) func() {
			loop.SetPromptAssembler(func(context.Context, PromptAssemblyInput) (PromptAssembly, error) { return PromptAssembly{}, broken })
			return func() { loop.SetPromptAssembler(nil) }
		},
	}
	for name, fail := range failures {
		for _, first := range []bool{true, false} {
			t.Run(name+map[bool]string{true: ", first turn", false: ", later turn"}[first], func(t *testing.T) {
				var seen []Message
				loop, live := preparationLoop(t, "preparation", dynamicModel(func(_ context.Context, messages []Message, _ []ToolSpec) (modeldata.AssistantMessage, error) {
					seen = messages
					return modeldata.AssistantMessage{Content: "done"}, nil
				}))
				if !first {
					if _, err := loop.RunTextTurn(t.Context(), "earlier"); err != nil {
						t.Fatal(err)
					}
				}
				repair := fail(loop)
				if _, err := loop.RunTextTurn(t.Context(), "do not lose this"); !errors.Is(err, broken) {
					t.Fatalf("turn error = %v", err)
				}
				repair()
				if _, err := loop.RunTextTurn(t.Context(), "go on"); err != nil {
					t.Fatal(err)
				}
				var kept int
				for _, message := range seen {
					if message.Content == "do not lose this" {
						kept++
					}
				}
				if kept != 1 || seen[0].Role != "system" {
					t.Fatalf("model saw the failed message %d times: %+v", kept, seen)
				}
				if err := sessionformat.ValidateV4Relationships(live.DurableEvents()); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestRequestHeaderFollowsToolChanges(t *testing.T) {
	loop, live := preparationLoop(t, "header-tools", &nativeAnswerModel{})
	tool := &dynamicProbe{label: "one"}
	loop.SetToolSource(func(context.Context, string) ([]Tool, error) { return []Tool{tool}, nil })
	run := func() []string {
		t.Helper()
		if _, err := loop.RunTextTurn(t.Context(), "hello"); err != nil {
			t.Fatal(err)
		}
		var descriptions []string
		for _, event := range live.DurableEvents() {
			var record struct {
				Header struct {
					Tools []struct{ Description string }
				}
			}
			if event.Type == "request/header" && json.Unmarshal(event.Data, &record) == nil {
				descriptions = append(descriptions, record.Header.Tools[0].Description)
			}
		}
		return descriptions
	}
	run()
	if got := run(); len(got) != 1 {
		t.Fatalf("unchanged tools logged headers %v", got)
	}
	tool = &dynamicProbe{label: "two"}
	if got := run(); len(got) != 2 || got[1] != "two" {
		t.Fatalf("changed tools logged headers %v", got)
	}
}

func TestRepeatedMessageIDIsAcceptedOnce(t *testing.T) {
	model := &nativeAnswerModel{}
	loop, live := preparationLoop(t, "repeated-message", model)
	message, err := json.Marshal(nativeTextMessage("message-1", "user", map[string]any{"kind": "user"}, "hello"))
	if err != nil {
		t.Fatal(err)
	}
	accept := func() {
		t.Helper()
		if id, err := loop.AcceptMessage(t.Context(), message); err != nil || id != "message-1" {
			t.Fatalf("accept = %q, %v", id, err)
		}
	}
	accept()
	accept()
	if waiting := len(live.Inbox().NextTurn); waiting != 1 {
		t.Fatalf("%d copies are waiting", waiting)
	}
	if _, _, err := loop.RunNext(t.Context()); err != nil {
		t.Fatal(err)
	}
	accept()
	if ran, _, err := loop.RunNext(t.Context()); ran || err != nil || model.calls != 1 {
		t.Fatalf("repeated message ran again: %v, %v, %d calls", ran, err, model.calls)
	}
	// A canceled message never ran, so sending it again must work.
	second, _ := json.Marshal(nativeTextMessage("message-2", "user", map[string]any{"kind": "user"}, "again"))
	for range 2 {
		if _, err := loop.AcceptMessage(t.Context(), second); err != nil {
			t.Fatal(err)
		}
		if len(live.Inbox().NextTurn) != 1 {
			t.Fatal("a canceled message was not accepted again")
		}
		if err := loop.CancelPending(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}
