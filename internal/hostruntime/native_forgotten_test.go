package hostruntime

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/memory"
	"kami/harness/session"
	"kami/internal/testsupport/session"
)

// forgottenModel keeps every request and answers with the given function.
type forgottenModel struct {
	mu       sync.Mutex
	requests []string
	answer   func(call int) session.AssistantMessage
}

func (m *forgottenModel) Complete(_ context.Context, messages []agent.Message, _ []agent.ToolSpec) (session.AssistantMessage, error) {
	m.mu.Lock()
	m.requests = append(m.requests, fmt.Sprintf("%+v", messages))
	call := len(m.requests)
	m.mu.Unlock()
	return m.answer(call), nil
}

func (m *forgottenModel) seen() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.requests...)
}

// startForgetting gives a running worker and what the owner's approval does to its
// open chats.
func startForgetting(t *testing.T, model agent.Model) (*NativeRuntime, func(ids ...string)) {
	t.Helper()
	store, err := sessionformat.OpenForgotten(filepath.Join(t.TempDir(), "forgotten.json"))
	if err != nil {
		t.Fatal(err)
	}
	phrases, err := memory.NewPhrases([]string{"Calle Luna 3"})
	if err != nil {
		t.Fatal(err)
	}
	factory := nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, model)
	factory.Forgotten = store
	worker := &NativeRuntime{Factory: factory, Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "root", Workspace: t.TempDir()}}
	if err := worker.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = worker.Close() })
	return worker, func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			if _, err := store.Forget(id, nil, phrases); err != nil {
				t.Error(err)
			}
		}
	}
}

func TestGoalGoesOnWithoutWhatWasForgotten(t *testing.T) {
	model := &forgottenModel{answer: func(call int) session.AssistantMessage {
		if call == 1 {
			return session.AssistantMessage{ToolCalls: []session.ToolRequest{{ID: "read-goal", Name: "get_goal", Arguments: `{}`}}}
		}
		return session.AssistantMessage{Content: "Still working"}
	}}
	worker, forget := startForgetting(t, model)
	worker.admission.Lock() // The first look for work must not start a round yet.
	admit := sync.OnceFunc(worker.admission.Unlock)
	defer admit()
	created, err := worker.live.Goals.Create(t.Context(), "Write the moving letter. The old address is Calle Luna 3.", 5)
	if err != nil {
		t.Fatal(err)
	}
	forget("root")
	// A new round limit says the objective again and must not bring the fact back.
	limit := uint64(1)
	edited, err := worker.live.Goals.Edit(t.Context(), sessionformat.GoalRef{ID: created.Goal.ID, Revision: created.Goal.Revision}, nil, &limit)
	if err != nil {
		t.Fatal(err)
	}
	paused, err := worker.live.Goals.Pause(t.Context(), sessionformat.GoalRef{ID: edited.Goal.ID, Revision: edited.Goal.Revision})
	if err != nil {
		t.Fatal(err)
	}
	admit()
	if _, err := worker.ResumeGoal(t.Context(), sessionformat.GoalRef{ID: paused.Goal.ID, Revision: paused.Goal.Revision}); err != nil {
		t.Fatal(err)
	}
	nativeWaitFor(t, func() bool {
		view, found, err := worker.GetGoal()
		return err == nil && found && view.Goal.Phase == "blocked"
	})
	requests := model.seen()
	if len(requests) != 2 {
		t.Fatalf("requests = %d: %s", len(requests), requests)
	}
	last := 0
	for i, request := range requests {
		// The second one also has the result of get_goal.
		n := strings.Count(request, "Write the moving letter.")
		if strings.Contains(request, "Calle") || n <= last {
			t.Fatalf("request %d = %s", i+1, request)
		}
		last = n
	}
}
