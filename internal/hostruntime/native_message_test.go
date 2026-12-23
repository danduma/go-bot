package hostruntime

import (
	"encoding/json"
	"testing"
	"time"

	"kami/harness/assembly"
)

func TestCancelMessagePreservesOtherConversationInput(t *testing.T) {
	for _, running := range []bool{false, true} {
		name := "queued"
		if running {
			name = "running"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			model := &nativeGateModel{started: make(chan struct{}), release: make(chan struct{})}
			store := &nativeRuntimeStore{}
			worker := &NativeRuntime{Factory: nativeRuntimeTestFactory(t, store, model), Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "shared-chat", Workspace: "/workspace"}}
			if err := worker.Start(ctx, false); err != nil {
				t.Fatal(err)
			}
			defer worker.Close()
			const taskID = "space-task"
			submitTask := func() {
				raw, _ := json.Marshal(map[string]any{"id": taskID, "role": "user", "source": map[string]string{"kind": "schedule"}, "content": []map[string]string{{"type": "text", "text": "Space action"}}})
				if _, err := worker.SubmitMessage(ctx, raw); err != nil {
					t.Fatal(err)
				}
			}
			if running {
				submitTask()
			} else if _, err := worker.SubmitText(ctx, "User's active message"); err != nil {
				t.Fatal(err)
			}
			select {
			case <-model.started:
			case <-time.After(3 * time.Second):
				t.Fatal("model did not start")
			}
			if !running {
				submitTask()
			}
			next, err := worker.SubmitText(ctx, "User's next message")
			if err != nil {
				t.Fatal(err)
			}
			if err = worker.CancelMessage(ctx, taskID); err != nil {
				t.Fatal(err)
			}
			if running {
				nativeWaitFor(t, func() bool { turn, _, _, _ := worker.MessageTurn(next); return turn != 0 })
				// A repeated cancel for an old action must not interrupt the user's later turn.
				if err = worker.CancelMessage(ctx, taskID); err != nil {
					t.Fatal(err)
				}
			}
			close(model.release)
			nativeWaitFor(t, func() bool { _, ended, normal, _ := worker.MessageTurn(next); return ended && normal })
			turn, ended, normal, err := worker.MessageTurn(taskID)
			if err != nil {
				t.Fatal(err)
			}
			if running && (turn == 0 || !ended || normal) {
				t.Fatalf("task cancellation: %d %v %v", turn, ended, normal)
			}
			if !running && turn != 0 {
				t.Fatal("cancelled queued action ran")
			}
		})
	}
}
