package hostruntime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go-bot/harness/agent"
	"go-bot/harness/assembly"
	"go-bot/harness/session"
	"go-bot/harness/workflow"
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

func TestResumedParentLearnsWhichChildrenStopped(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	tree := &nativeTreeStore{}
	start := func(model agent.Model, resume bool) *NativeRuntime {
		t.Helper()
		factory := nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, model)
		factory.Storage = nativeTreeNode{tree: tree, id: "root"}
		worker := &NativeRuntime{Factory: factory, Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "root", Workspace: "/workspace"}}
		if err := worker.Start(ctx, resume); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = worker.Close() })
		return worker
	}
	first := start(nativeRuntimeModel{}, false)
	finished, err := first.SpawnChild(ctx, "root", "Finished", "Find an answer", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.RunWorkflowChildObserved(ctx, "root", "Inspect", workflow.AgentOptions{}, func(id string) {
		data, _ := json.Marshal(map[string]any{"runId": "run", "seq": 1, "label": "Inspect", "childId": id})
		if _, err := first.live.Session.Append(sessionformat.EventInput{Type: "tool-workflow/agent-start", Data: data}); err != nil {
			t.Error(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	nativeWaitFor(t, func() bool { return countSettlements(tree, finished) == 1 })
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	model := cancelWaitingModel{make(chan struct{}, 4)}
	second := start(model, true)
	stopped, err := second.SpawnChild(ctx, "root", "Stopped", "Find an answer", false)
	if err != nil {
		t.Fatal(err)
	}
	<-model.entered
	second.Abort() // The Host goes away while the child works.
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if countSettlements(tree, stopped) != 0 {
		t.Fatal("test needs a child without a settlement")
	}

	for range 2 { // A later resume does not repeat the notice.
		third := start(nativeRuntimeModel{}, true)
		nativeWaitFor(t, func() bool {
			activity, err := third.Activity()
			return err == nil && activity.Idle
		})
		if err := third.Close(); err != nil {
			t.Fatal(err)
		}
		if n := countSettlements(tree, stopped); n != 1 {
			t.Fatalf("stopped child notices = %d", n)
		}
	}
	entries, err := sessionformat.FoldSubagentCatalog(nativeTreeEvents(nativeTreeNode{tree: tree, id: "root"}), 0)
	if err != nil || len(entries) != 3 {
		t.Fatalf("children = %+v, %v", entries, err)
	}
	for _, entry := range entries {
		want := 1
		if entry.ChildID != finished && entry.ChildID != stopped {
			want = 0 // The workflow child.
		}
		if n := countSettlements(tree, entry.ChildID); n != want {
			t.Fatalf("child %s notices = %d, want %d", *entry.Label, n, want)
		}
	}
}

func TestInterruptedChildOwesNoReport(t *testing.T) {
	catalog := sessionformat.Event{Type: "subagent/catalog", Data: json.RawMessage(`{"version":0,"childId":"child","childCreatedAt":1,"mode":"continuable","label":"Research"}`)}
	call := func(name string) sessionformat.Event {
		return sessionformat.Event{Type: "assistant/message", Data: json.RawMessage(`{"message":{"content":[{"type":"tool-call","id":"1","name":"` + name + `","arguments":"{\"agent_id\":\"child\"}"}]}}`)}
	}
	for _, test := range []struct {
		events []sessionformat.Event
		want   int
	}{
		{[]sessionformat.Event{catalog}, 1},
		{[]sessionformat.Event{catalog, call("interrupt_agent")}, 0},
		{[]sessionformat.Event{catalog, call("interrupt_agent"), call("send_message")}, 1},
	} {
		if got := unreportedChildren(test.events); len(got) != test.want {
			t.Fatalf("unreported = %v, want %d", got, test.want)
		}
	}
}
