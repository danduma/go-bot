package hostruntime

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"go-bot/harness/agent"
	"go-bot/harness/assembly"
	"go-bot/harness/workflow"
	"go-bot/internal/testsupport/session"
)

func capacityWorker(t *testing.T, model agent.Model) (*NativeRuntime, *nativeTreeStore) {
	t.Helper()
	tree := &nativeTreeStore{}
	factory := nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, model)
	factory.Storage = nativeTreeNode{tree: tree, id: "root"}
	worker := &NativeRuntime{Factory: factory, Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "root", Workspace: t.TempDir()}}
	if err := worker.Start(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = worker.Close() })
	return worker, tree
}

func TestFinishedChildrenGiveUpTheirCapacitySlots(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	worker, tree := capacityWorker(t, nativeRuntimeModel{})
	ids := []string{}
	for i := range maxNativeChildren + 2 {
		id, err := worker.SpawnChild(ctx, "root", "Research", "Find an answer", false)
		if err != nil {
			t.Fatalf("spawn %d: %v", i+1, err)
		}
		ids = append(ids, id)
		nativeWaitFor(t, func() bool { return !childWorking(t, worker, id) })
	}
	// Cold and warm children all still accept a follow-up.
	for _, id := range ids {
		if _, err := worker.SendChildMessage(ctx, "root", id, "Continue"); err != nil {
			t.Fatal(err)
		}
		nativeWaitFor(t, func() bool { return countTurnEnds(tree, id) == 2 && !childWorking(t, worker, id) })
	}
	if result, err := worker.RunWorkflowChild(ctx, "root", "Inspect", workflow.AgentOptions{}); err != nil || !result.Completed {
		t.Fatalf("workflow child = %+v, %v", result, err)
	}
}

func childWorking(t *testing.T, worker *NativeRuntime, id string) bool {
	t.Helper()
	children, err := worker.ListChildren(context.Background(), "root")
	if err != nil {
		t.Fatal(err)
	}
	for _, child := range children {
		if child.SessionID == id {
			return child.Activity == "running" || countTurnEnds(worker.Factory.Storage.(nativeTreeNode).tree, id) == 0
		}
	}
	return true
}

func countTurnEnds(tree *nativeTreeStore, id string) int {
	count := 0
	for _, event := range nativeTreeEvents(nativeTreeNode{tree: tree, id: id}) {
		if event.Type == "turn/end" {
			count++
		}
	}
	return count
}

// whileAllWork retries while every slot has a working child.
func whileAllWork(ctx context.Context, call func() error) error {
	for {
		err := call()
		if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "capacity") {
			return err
		}
		time.Sleep(time.Millisecond)
	}
}

func TestClosingIdleChildrenLosesNoMessageOrSettlement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	worker, tree := capacityWorker(t, nativeRuntimeModel{})
	var mu sync.Mutex
	sent := map[string][]string{}
	var group sync.WaitGroup
	for lane := range 4 {
		group.Go(func() {
			var previous string
			for i := range 12 {
				var id string
				if err := whileAllWork(ctx, func() (err error) {
					id, err = worker.SpawnChild(ctx, "root", "Research", "Find an answer", false)
					return err
				}); err != nil {
					t.Error(err)
					return
				}
				for _, target := range []string{previous, id} {
					if target == "" {
						continue
					}
					text := fmt.Sprintf("follow-up %d-%d-%s.", lane, i, target)
					if err := whileAllWork(ctx, func() error {
						_, err := worker.SendChildMessage(ctx, "root", target, text)
						return err
					}); err != nil {
						t.Error(err)
						return
					}
					mu.Lock()
					sent[target] = append(sent[target], text)
					mu.Unlock()
				}
				previous = id
			}
		})
	}
	group.Wait()
	root := nativeTreeNode{tree: tree, id: "root"}
	for id, texts := range sent {
		for _, text := range texts {
			nativeWaitFor(t, func() bool {
				for _, event := range nativeTreeEvents(nativeTreeNode{tree: tree, id: id}) {
					if event.Type == "user/message" && strings.Contains(string(event.Data), text) {
						return true
					}
				}
				return false
			})
		}
		nativeWaitFor(t, func() bool {
			settled := 0
			for _, event := range nativeTreeEvents(root) {
				if event.Type == "agent/inbox/spliced" && strings.Contains(string(event.Data), `"subagent-settled"`) {
					settled += strings.Count(string(event.Data), `"senderSessionId":"`+id)
				}
			}
			return settled == countTurnEnds(tree, id)
		})
	}
}

type parallelChildModel struct {
	mu            sync.Mutex
	running, peak int
	full, release chan struct{}
}

func (m *parallelChildModel) Complete(ctx context.Context, _ []agent.Message, _ []agent.ToolSpec) (session.AssistantMessage, error) {
	m.mu.Lock()
	m.running++
	if m.running > m.peak {
		m.peak = m.running
	}
	if m.running == maxNativeChildren {
		close(m.full)
	}
	m.mu.Unlock()
	select {
	case <-m.release:
	case <-ctx.Done():
	}
	m.mu.Lock()
	m.running--
	m.mu.Unlock()
	return session.AssistantMessage{Content: "done"}, ctx.Err()
}

func TestWorkflowAgentsWaitForACapacitySlot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	model := &parallelChildModel{full: make(chan struct{}), release: make(chan struct{})}
	worker, _ := capacityWorker(t, model)
	go func() {
		select {
		case <-model.full:
			time.Sleep(50 * time.Millisecond) // Let the surplus agents ask for a slot.
			close(model.release)
		case <-ctx.Done():
		}
	}()
	total := maxNativeChildren + 4
	result, err := workflow.ExecuteRun(ctx, fmt.Sprintf(`return (await parallel(Array.from({length: %d}, (_, i) => () => agent("task " + i)))).length`, total), nil,
		workflow.Limits{MaxConcurrentAgents: total}, workflow.Observer{}, func(ctx context.Context, prompt string, options workflow.AgentOptions) (workflow.AgentResult, error) {
			return worker.RunWorkflowChild(ctx, "root", prompt, options)
		})
	if err != nil || fmt.Sprint(result.Value) != fmt.Sprint(total) {
		t.Fatalf("workflow = %+v, %v", result, err)
	}
	if model.peak != maxNativeChildren {
		t.Fatalf("peak children = %d", model.peak)
	}
}
