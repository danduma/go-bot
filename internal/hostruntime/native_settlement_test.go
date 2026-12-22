package hostruntime

import (
	"context"
	"strings"
	"testing"
	"time"

	"go-bot/harness/agent"
	"go-bot/harness/assembly"
	"go-bot/internal/modelsettings"
)

func countSettlements(tree *nativeTreeStore, child string) int {
	count := 0
	for _, event := range nativeTreeEvents(nativeTreeNode{tree: tree, id: "root"}) {
		if event.Type == "agent/inbox/spliced" && strings.Contains(string(event.Data), `"subagent-settled"`) {
			count += strings.Count(string(event.Data), `"senderSessionId":"`+child)
		}
	}
	return count
}

func TestChildThatCannotStartATurnReportsToItsParent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tree := &nativeTreeStore{}
	factory := nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, nativeRuntimeModel{})
	factory.Storage = nativeTreeNode{tree: tree, id: "root"}
	factory.ResolveTurnModel = func(context.Context) (agent.TurnModel, error) {
		return agent.TurnModel{}, modelsettings.ErrUnconfigured
	}
	worker := &NativeRuntime{Factory: factory, Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "root", Workspace: t.TempDir()}}
	if err := worker.Start(ctx, false); err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	id, err := worker.SpawnChild(ctx, "root", "Research", "Find an answer", false)
	if err != nil {
		t.Fatal(err)
	}
	nativeWaitFor(t, func() bool { return countSettlements(tree, id) == 1 })
}
