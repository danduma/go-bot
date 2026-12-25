package hostruntime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/internal/modeldata"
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
			const taskID = "app-task"
			submitTask := func() {
				raw, _ := json.Marshal(map[string]any{"id": taskID, "role": "user", "source": map[string]string{"kind": "schedule"}, "content": []map[string]string{{"type": "text", "text": "App action"}}})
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

func TestMessageResultHasNoMarkers(t *testing.T) {
	model := &nativeMarkerModel{}
	worker := &NativeRuntime{Factory: nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, model), Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "markers", Workspace: "/workspace"}}
	if err := worker.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	id, err := worker.SubmitText(t.Context(), "I passed!")
	if err != nil {
		t.Fatal(err)
	}
	nativeWaitFor(t, func() bool { _, ended, _, _ := worker.MessageTurn(id); return ended })
	if _, _, normal, text, err := worker.MessageResult(id); err != nil || !normal || strings.TrimSpace(text) != "Well done!" {
		t.Fatalf("result = %q, %v, %v", text, normal, err)
	}
	marks, err := worker.ChatMarks()
	if err != nil || len(marks.Reactions) != 1 || marks.Reactions[0].MessageID != id || marks.Reactions[0].Emoji != "🎉" {
		t.Fatalf("marks = %+v, %v", marks, err)
	}
}

type nativeMarkerModel struct{}

func (*nativeMarkerModel) Complete(context.Context, []agent.Message, []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	return modeldata.AssistantMessage{Content: "[[react:🎉]]\nWell done!\n```replies\nThanks\n```"}, nil
}
