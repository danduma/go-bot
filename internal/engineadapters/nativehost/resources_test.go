package nativehost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"go-bot/enginebridge"
	"go-bot/harness/agent"
	"go-bot/internal/modeldata"
)

type presentingModel struct{ path string }

func (m *presentingModel) Complete(_ context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	for _, message := range messages {
		if message.Role == "tool" {
			return modeldata.AssistantMessage{Content: "Report ready."}, nil
		}
	}
	args, _ := json.Marshal(map[string]any{"files": []map[string]string{{"path": m.path}}})
	return modeldata.AssistantMessage{ToolCalls: []modeldata.ToolRequest{{ID: "present-report", Name: "present", Arguments: string(args)}}}, nil
}

func TestResultLeavesPresentEventsInNativeSession(t *testing.T) {
	root := t.TempDir()
	model := &presentingModel{}
	e := testEngine(t, root, model)
	s, err := e.Create(context.Background(), enginebridge.SessionOptions{Scope: "team"})
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(root, "workspaces", s.(*session).nativeID())
	if err = os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	model.path = filepath.Join(workspace, "report.txt")
	if err = os.WriteFile(model.path, []byte("final report"), 0600); err != nil {
		t.Fatal(err)
	}
	ref, err := s.Submit(context.Background(), textInput("Deliver the report."))
	if err != nil {
		t.Fatal(err)
	}
	out := awaitNative(t, s, ref)
	if len(out.Content) != 1 || out.Content[0].Text != "Report ready." {
		t.Fatalf("execution result collected native present: %+v", out)
	}
	events, err := s.(*session).runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		found = found || event.Type == "deliverables/presented"
	}
	if !found {
		t.Fatal("native presentation event was lost")
	}
	next, err := s.Submit(context.Background(), textInput("Continue."))
	if err != nil {
		t.Fatal(err)
	}
	out = awaitNative(t, s, next)
	if len(out.Content) != 1 || out.Content[0].Type != "text" {
		t.Fatalf("previous turn's deliverable leaked into this result: %+v", out)
	}
}
