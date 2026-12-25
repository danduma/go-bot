package hostruntime

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/memory"
	"kami/harness/session"
	"kami/harness/workflow"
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
	factory.Storage = nativeTreeNode{tree: &nativeTreeStore{}, id: "root"}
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

func TestHelperAnswerFromBeforeForgettingIsCut(t *testing.T) {
	entered, release := make(chan struct{}, 1), make(chan struct{})
	model := &forgottenModel{answer: func(call int) session.AssistantMessage {
		if call > 1 {
			return session.AssistantMessage{Content: "done"}
		}
		entered <- struct{}{}
		<-release
		return session.AssistantMessage{Content: "The old address was Calle Luna 3."}
	}}
	t.Run("background helper", func(t *testing.T) {
		worker, forget := startForgetting(t, model)
		child, err := worker.SpawnChild(t.Context(), "root", "Research", "Find an answer", false)
		if err != nil {
			t.Fatal(err)
		}
		waitEntered(t, entered)
		forget("root", child) // The parent is idle.
		release <- struct{}{}
		nativeWaitFor(t, func() bool { return len(model.seen()) == 2 })
		if notice := model.seen()[1]; strings.Contains(notice, "Calle") || !strings.Contains(notice, sessionformat.ForgottenText) || !strings.Contains(notice, child) {
			t.Fatalf("the parent sees %s", notice)
		}
	})
	t.Run("workflow helper", func(t *testing.T) {
		model.mu.Lock()
		model.requests = nil
		model.mu.Unlock()
		worker, forget := startForgetting(t, model)
		var child string
		var result workflow.AgentResult
		var err error
		done := make(chan struct{})
		go func() {
			defer close(done)
			result, err = worker.RunWorkflowChildObserved(t.Context(), "root", "Find an answer", workflow.AgentOptions{}, func(id string) { child = id })
		}()
		waitEntered(t, entered)
		forget("root", child)
		release <- struct{}{}
		<-done
		if err != nil || !result.Completed || result.Value != sessionformat.ForgottenText {
			t.Fatalf("the workflow gets %+v, %v", result, err)
		}
	})
}

func waitEntered(t *testing.T, entered <-chan struct{}) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the helper did not ask its model")
	}
}
