package hostruntime

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/session"
	"kami/internal/executor"
	"kami/internal/testsupport/session"
)

type offeredToolsModel struct {
	mu    sync.Mutex
	names []string
}

func (m *offeredToolsModel) Complete(_ context.Context, _ []agent.Message, specs []agent.ToolSpec) (session.AssistantMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, spec := range specs {
		m.names = append(m.names, spec.Name)
	}
	return session.AssistantMessage{Content: "done"}, nil
}

// Work is given only to the coding agents that the Host adds. A chat without them has no
// second kind of worker to fall back to.
func TestChatHasNoNativeWorkers(t *testing.T) {
	workspace, model := t.TempDir(), &offeredToolsModel{}
	claims := &session.ProcessClaims{}
	factory := nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, model)
	factory.Storage = executor.NativeFileStorage{SessionID: "chat", Store: sessionformat.FileStore{
		Root: filepath.Join(t.TempDir(), "sessions"), ProjectCWD: workspace, Claim: claims.Acquire}}
	worker := &NativeRuntime{Factory: factory, Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "chat", Workspace: workspace}}
	if err := worker.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	id, err := worker.SubmitText(t.Context(), "Hello")
	if err != nil {
		t.Fatal(err)
	}
	nativeWaitFor(t, func() bool { _, ended, _, _ := worker.MessageTurn(id); return ended })
	model.mu.Lock()
	defer model.mu.Unlock()
	if !slices.Contains(model.names, "readfile") {
		t.Fatalf("the chat lost its own tools: %v", model.names)
	}
	for _, name := range []string{"subagent", "send_message", "interrupt_agent", "list_agents", "workflow"} {
		if slices.Contains(model.names, name) {
			t.Errorf("the chat offers %s without coding agents", name)
		}
	}
}
