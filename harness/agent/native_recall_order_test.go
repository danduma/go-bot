package agent

import (
	"context"
	"testing"
	"time"

	"kami/harness/recall"
	"kami/harness/session"
	"kami/internal/modeldata"
)

type askedModel chan struct{}

func (m askedModel) Complete(context.Context, []Message, []ToolSpec) (modeldata.AssistantMessage, error) {
	m <- struct{}{}
	return modeldata.AssistantMessage{Content: "At 14:52."}, nil
}

// Nothing is written before the notes are chosen, however long that takes.
func TestNoTextBeforeTheNotesAreChosen(t *testing.T) {
	s, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, ID: "order", CreatedAt: 1}, &nativeTestJournal{})
	if err != nil {
		t.Fatal(err)
	}
	model := make(askedModel, 1)
	loop, err := NewNativeLoop(s, model, "provider", "model", "prompt", nil, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	choosing, chosen := make(chan struct{}), make(chan struct{})
	loop.SetRecall(func(context.Context, recall.Turn) (recall.Result, error) {
		close(choosing)
		<-chosen
		return recall.Result{Chosen: "The train leaves at 14:52."}, nil
	}, "", "")
	done := make(chan error, 1)
	go func() { _, err := loop.RunTextTurn(context.Background(), "When does it leave?"); done <- err }()
	<-choosing
	select {
	case <-model:
		t.Fatal("the model was asked before the notes were chosen")
	case <-time.After(100 * time.Millisecond):
	}
	close(chosen)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(model) != 1 {
		t.Fatal("the model was not asked")
	}
}
