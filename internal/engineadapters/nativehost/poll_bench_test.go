package nativehost

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/harness/agent"
	"go-bot/harness/assembly"
	sessionformat "go-bot/harness/session"
	"go-bot/internal/hostruntime"
	modeldata "go-bot/internal/testsupport/session"
)

// longSession opens a session with a long journal and one turn that waits.
func longSession(t testing.TB, events int) (enginebridge.Session, enginebridge.RunRef) {
	t.Helper()
	model := &waitingModel{started: make(chan struct{})}
	e := testEngine(t, t.TempDir(), model)
	build := e.Host.Build
	e.Host.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err != nil {
			return nil, err
		}
		runtime.Factory.BeforePublish = func(ctx context.Context, live *assembly.NativeLive) error {
			data, _ := json.Marshal(map[string]any{"runId": "run", "seq": 1, "outcome": "completed"})
			for range events {
				if _, err := live.Session.Append(sessionformat.EventInput{Type: "tool-workflow/agent-end", Data: data}); err != nil {
					return err
				}
			}
			return live.Session.Flush(ctx)
		}
		return runtime, nil
	}
	s, err := e.Create(context.Background(), enginebridge.SessionOptions{Scope: "team"})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := NativeSessionID(s.Ref())
	t.Cleanup(func() { _ = e.Host.DisposeSession(context.Background(), id) })
	ref, err := s.Submit(context.Background(), textInput(strings.Repeat("work ", 200)))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-model.started:
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not start")
	}
	return s, ref
}

type waitingModel struct{ started chan struct{} }

func (m *waitingModel) Complete(ctx context.Context, _ []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	close(m.started)
	<-ctx.Done()
	return modeldata.AssistantMessage{}, ctx.Err()
}

func BenchmarkInspectRunningTurn(b *testing.B) {
	for _, events := range []int{100, 10_000} {
		b.Run(fmt.Sprint(events), func(b *testing.B) {
			s, ref := longSession(b, events)
			b.ReportAllocs()
			for b.Loop() {
				if state, err := s.Inspect(context.Background(), ref); err != nil || state.Execution != "running" {
					b.Fatal(state, err)
				}
			}
		})
	}
}

func TestInspectReadsOnlyNewEvents(t *testing.T) {
	s, ref := longSession(t, 3000)
	inspect := func() {
		if state, err := s.Inspect(context.Background(), ref); err != nil || state.Execution != "running" {
			t.Fatal(state, err)
		}
	}
	inspect()
	if allocations := testing.AllocsPerRun(20, inspect); allocations > 100 {
		t.Fatalf("a repeated poll of a long session made %.0f allocations", allocations)
	}
}
