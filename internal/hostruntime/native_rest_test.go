package hostruntime

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/assembly"
	sessionformat "kami/harness/session"
	"kami/internal/modeldata"
)

// restModel answers at once. Its summaries wait for the test.
type restModel struct {
	mu       sync.Mutex
	asked    []string // the last words of each request
	summary  chan struct{}
	finish   chan struct{}
	canceled chan struct{}
}

func (m *restModel) Complete(ctx context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	if agent.ModelCallOptionsFromContext(ctx).Purpose == "compaction" {
		m.summary <- struct{}{}
		select {
		case <-m.finish:
			return modeldata.AssistantMessage{Content: "They talked about letters."}, nil
		case <-ctx.Done():
			m.canceled <- struct{}{}
			return modeldata.AssistantMessage{}, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	all := ""
	for _, message := range messages {
		all += message.Content + "\n"
	}
	m.asked = append(m.asked, all)
	return modeldata.AssistantMessage{Content: "Yes."}, nil
}

func (m *restModel) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.asked...)
}

func restingWorker(t *testing.T, id string) (*NativeRuntime, *restModel) {
	t.Helper()
	model := &restModel{summary: make(chan struct{}, 4), finish: make(chan struct{}), canceled: make(chan struct{}, 4)}
	factory := nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, model)
	factory.Limits.ContextWindowTokens, factory.Limits.ReservedOutputTokens, factory.Limits.ContextHeadroomTokens = 20_000, 1000, 1000
	worker := &NativeRuntime{Factory: factory, Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: id, Workspace: "/workspace"}}
	if err := worker.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { worker.Abort(); _ = worker.Close() })
	return worker, model
}

func soon(t *testing.T, what string, channel <-chan struct{}) {
	t.Helper()
	select {
	case <-channel:
	case <-time.After(10 * time.Second):
		t.Fatal("not in time: " + what)
	}
}

// fill makes the conversation long enough to be compacted after a reply, but not before one.
func fill(t *testing.T, worker *NativeRuntime, model *restModel) {
	t.Helper()
	for turn := 1; ; turn++ {
		if turn > 40 {
			t.Fatal("the conversation was never compacted")
		}
		if _, err := worker.SubmitText(t.Context(), strings.Repeat("letter ", 700)); err != nil {
			t.Fatal(err)
		}
		waitNativeTurn(t, worker, turn)
		select {
		case <-model.summary:
			events, _ := worker.DurableSessionEvents()
			if last := worker.live.Session.TurnBoundary(sessionformat.LiveCut); last.Open || len(model.requests()) != turn {
				t.Fatalf("the reply had to wait: %+v, %d events", last, len(events))
			}
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func outcomes(t *testing.T, worker *NativeRuntime) (done, failed int) {
	t.Helper()
	events, err := worker.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "compaction/end" {
			var end struct{ Error json.RawMessage }
			if _ = json.Unmarshal(event.Data, &end); end.Error == nil {
				done++
			} else {
				failed++
			}
		}
	}
	return done, failed
}

func TestALongChatIsCompactedAfterTheReply(t *testing.T) {
	worker, model := restingWorker(t, "rest-compact")
	fill(t, worker, model)
	if activity, err := worker.Activity(); err != nil || activity.Idle {
		t.Fatalf("%+v %v", activity, err)
	}
	close(model.finish)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if activity, _ := worker.Activity(); activity.Idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("it does not come to rest")
		}
	}
	if done, failed := outcomes(t, worker); done != 1 || failed != 0 {
		t.Fatalf("%d compactions, %d failed", done, failed)
	}
	turns := len(model.requests())
	if _, err := worker.SubmitText(t.Context(), "And now?"); err != nil {
		t.Fatal(err)
	}
	waitNativeTurn(t, worker, turns+1)
	if last := model.requests()[turns]; !strings.Contains(last, "They talked about letters.") || !strings.Contains(last, "And now?") {
		t.Fatalf("%.300s", last)
	}
	if done, _ := outcomes(t, worker); done != 1 {
		t.Fatal("the next message had to wait for another one")
	}
}

func TestAMessageDoesNotWaitForTheCompaction(t *testing.T) {
	worker, model := restingWorker(t, "rest-interrupted")
	fill(t, worker, model)
	turns := len(model.requests())
	if _, err := worker.SubmitText(t.Context(), "And now?"); err != nil {
		t.Fatal(err)
	}
	soon(t, "the summary is given up", model.canceled)
	waitNativeTurn(t, worker, turns+1)
	if last := model.requests()[turns]; strings.Count(last, "letter letter") == 0 || strings.Contains(last, "<compacted-summary>") {
		t.Fatalf("the conversation has changed: %.300s", last)
	}
	if done, failed := outcomes(t, worker); done != 0 || failed == 0 {
		t.Fatalf("%d compactions, %d failed", done, failed)
	}
	events, _ := worker.DurableSessionEvents()
	if _, err := sessionformat.RestoreLiveSession(sessionformat.PhysicalArtifact{Header: worker.live.Session.Header(), Events: events}, discardJournal{}); err != nil {
		t.Fatalf("the journal cannot be read again: %v", err)
	}
}

type discardJournal struct{}

func (discardJournal) Append(context.Context, []sessionformat.Event) error { return nil }
func (discardJournal) Close() error                                        { return nil }

func TestAnOpenedChatHasItsToolsReady(t *testing.T) {
	factory := nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, nativeRuntimeModel{})
	ready := make(chan struct{}, 8)
	factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
		ready <- struct{}{}
		return nil, nil
	}
	worker := &NativeRuntime{Factory: factory, Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "rest-ready", Workspace: "/workspace"}}
	if err := worker.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	soon(t, "the tools are ready before anybody writes", ready)
	if events, _ := worker.DurableSessionEvents(); strings.Contains(string(mustEncode(events)), "turn/start") {
		t.Fatal("getting ready began a turn")
	}
}

func mustEncode(value any) []byte { raw, _ := json.Marshal(value); return raw }
