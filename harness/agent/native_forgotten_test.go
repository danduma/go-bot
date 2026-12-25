package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/modeldata"
	"kami/thirdparty/llm"
)

// forgettingModel lets the owner forget something while a request is being answered.
type forgettingModel struct {
	during   func(summary bool) error
	requests []string
}

func (m *forgettingModel) Complete(_ context.Context, messages []Message, _ []ToolSpec) (modeldata.AssistantMessage, error) {
	m.requests = append(m.requests, fmt.Sprintf("%+v", messages))
	summary := messages[len(messages)-1].Content == nativeCompactionInstruction
	if m.during != nil {
		if err := m.during(summary); err != nil {
			return modeldata.AssistantMessage{}, err
		}
	}
	if summary {
		return modeldata.AssistantMessage{Content: "- Lives at Calle Luna 3.\n- Likes tea."}, nil
	}
	return modeldata.AssistantMessage{Content: "ack"}, nil
}

func forgettingLoop(t *testing.T, model Model) (*NativeLoop, func()) {
	t.Helper()
	store, err := sessionformat.OpenForgotten(filepath.Join(t.TempDir(), "forgotten.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, ID: "forgetting", CreatedAt: 1}, &nativeTestJournal{})
	if err != nil {
		t.Fatal(err)
	}
	s.UseForgotten(store)
	loop, err := NewNativeLoop(s, model, "provider", "model", "prompt", nil, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	phrases, err := memory.NewPhrases([]string{"Calle Luna 3"})
	if err != nil {
		t.Fatal(err)
	}
	return loop, func() {
		t.Helper()
		if _, err := store.Forget("forgetting", nil, phrases); err != nil {
			t.Error(err)
		}
	}
}

func TestSummaryFromBeforeForgettingIsCut(t *testing.T) {
	model := &forgettingModel{}
	loop, forget := forgettingLoop(t, model)
	for _, text := range []string{"I live at Calle Luna 3. " + strings.Repeat("a", 1600), strings.Repeat("b", 1600), strings.Repeat("c", 1600)} {
		if _, err := loop.RunTextTurn(t.Context(), text); err != nil {
			t.Fatal(err)
		}
	}
	model.during = func(summary bool) error {
		if summary {
			forget()
		}
		return nil
	}
	if compacted, err := loop.CompactNow(t.Context()); err != nil || !compacted {
		t.Fatalf("compact = %t, %v", compacted, err)
	}
	model.requests = nil
	if _, err := loop.RunTextTurn(t.Context(), "Go on."); err != nil {
		t.Fatal(err)
	}
	if len(model.requests) != 1 || strings.Contains(model.requests[0], "Calle") || !strings.Contains(model.requests[0], "Likes tea.") {
		t.Fatalf("requests after forgetting: %s", model.requests)
	}
	if history := loop.RecallHistory(); strings.Contains(strings.Join(history, "\n"), "Calle") {
		t.Fatalf("recall history = %q", history)
	}
}

func TestRetryAfterForgettingBuildsTheRequestAgain(t *testing.T) {
	model := &forgettingModel{}
	loop, forget := forgettingLoop(t, model)
	loop.retryPolicy.wait = func(context.Context, time.Duration) error { return nil }
	failed := false
	model.during = func(bool) error {
		if failed {
			return nil
		}
		failed = true
		forget()
		return &llm.ModelError{Code: llm.ModelErrorUpstreamNetwork, Cause: errors.New("connection reset")}
	}
	if _, err := loop.RunTextTurn(t.Context(), "I live at Calle Luna 3."); err != nil {
		t.Fatal(err)
	}
	if len(model.requests) != 2 || !strings.Contains(model.requests[0], "Calle") || strings.Contains(model.requests[1], "Calle") {
		t.Fatalf("requests = %s", model.requests)
	}
}
