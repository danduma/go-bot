package nativehost

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/harness/agent"
	"go-bot/internal/hostruntime"
	"go-bot/internal/inputattachments"
	"go-bot/internal/modeldata"
)

type boundaryModel struct {
	mu      sync.Mutex
	calls   [][]agent.Message
	started chan struct{}
	release chan struct{}
}

func (m *boundaryModel) Complete(ctx context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	m.mu.Lock()
	m.calls = append(m.calls, append([]agent.Message{}, messages...))
	first := len(m.calls) == 1
	m.mu.Unlock()
	if first {
		close(m.started)
		select {
		case <-ctx.Done():
			return modeldata.AssistantMessage{}, ctx.Err()
		case <-m.release:
		}
	}
	return modeldata.AssistantMessage{Content: "Boundary result"}, nil
}
func TestBoundaryDeliveryJoinsRunningTurnAndKeepsResources(t *testing.T) {
	m := &boundaryModel{started: make(chan struct{}), release: make(chan struct{})}
	e := testEngine(t, t.TempDir(), m)
	t.Cleanup(func() {
		select {
		case <-m.release:
		default:
			close(m.release)
		}
	})
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "external-test"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Submit(t.Context(), enginebridge.Input{Observations: []enginebridge.Observation{{SourceRef: "first", Author: enginebridge.Author{Kind: "user", Label: "User"}, Content: []enginebridge.ContentBlock{{Type: "text", Text: "First request"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.started:
	case <-time.After(3 * time.Second):
		t.Fatal("model never started")
	}
	file, err := (inputattachments.Store{Files: e.Files, Images: e.Images}).Save(t.Context(), enginebridge.ResourceUpload{Name: "supplement.txt", MediaType: "text/plain", Reader: strings.NewReader("Boundary attachment")})
	if err != nil {
		t.Fatal(err)
	}
	boundary := s.(enginebridge.BoundarySession)
	d, err := boundary.Deliver(t.Context(), enginebridge.Input{Observations: []enginebridge.Observation{{SourceRef: "supplement", Author: enginebridge.Author{Kind: "bot", Label: "Other member"}, Content: []enginebridge.ContentBlock{{Type: "text", Text: "New boundary information"}, {Type: "file", Resource: &file}}}}})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := boundary.InspectDelivery(t.Context(), d)
	if err != nil || pending.Context == "applied" {
		t.Fatal("pending input reported applied", pending, err)
	}
	close(m.release)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		state, err := s.Inspect(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		if state.Execution == "completed" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	applied, err := boundary.InspectDelivery(t.Context(), d)
	if err != nil || applied.Context != "applied" || applied.Run == nil {
		t.Fatal(applied, err)
	}
	events, err := s.(*session).runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	a, _ := inputTurn(events, r.Handle)
	b, _ := inputTurn(events, d.Handle)
	if a == 0 || a != b {
		t.Fatal("boundary input created a separate turn", a, b)
	}
	firstOutput, err := s.Result(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	boundaryOutput, err := s.Result(t.Context(), *applied.Run)
	if err != nil || firstOutput.ID != boundaryOutput.ID {
		t.Fatal("same turn projected as two final outputs", firstOutput, boundaryOutput, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.calls) != 2 {
		t.Fatal("input not processed at next step", len(m.calls))
	}
	foundText, foundFile := false, false
	for _, msg := range m.calls[1] {
		foundText = foundText || strings.Contains(msg.Content, "New boundary information")
		foundFile = foundFile || strings.Contains(msg.Content, "supplement.txt")
	}
	if !foundText || !foundFile {
		t.Fatal("boundary formatter lost text or file")
	}
}

func TestResumeInstallsContextBeforeRuntimeActivation(t *testing.T) {
	root := t.TempDir()
	first := testEngine(t, root, &recordingModel{})
	session, err := first.Create(t.Context(), enginebridge.SessionOptions{Scope: "external-test"})
	if err != nil {
		t.Fatal(err)
	}
	ref := session.Ref()
	if err := first.Host.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	resumed := testEngine(t, root, &recordingModel{})
	configured := false
	build := resumed.Host.Build
	resumed.Host.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		record, err := resumed.Metadata.Read(id)
		if err != nil || record.Context.Text != "Restored complete context" {
			t.Error("context not installed before runtime activation", record.Context, err)
		}
		configured = true
		return build(id, resume)
	}
	got, err := resumed.ResumeConfigured(t.Context(), ref, enginebridge.SessionContext{Text: "Restored complete context"})
	if err != nil || !configured || got.Ref() != ref {
		t.Fatal("did not resume configured session", err)
	}
}
