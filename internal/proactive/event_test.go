package proactive

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func examplePluginEvent() PluginEvent {
	return PluginEvent{EventInput: EventInput{Type: "pull_request.review_submitted", Data: json.RawMessage(`{"pullRequest":123}`)}, Source: PluginSource{Kind: "plugin", PluginID: "github", InstanceID: "work"}}
}

func TestPluginEventRejectsInvalidOrOversizedFacts(t *testing.T) {
	for _, input := range []EventInput{
		{Data: json.RawMessage(`{}`)},
		{Type: "mail", Data: json.RawMessage(`[]`)},
		{Type: "mail", Data: json.RawMessage(`null`)},
		{Type: "mail", Data: json.RawMessage(`{}`), OccurredAt: "2026-12-03T10:00:00"},
		{Type: "mail", Data: json.RawMessage(`{"body":"` + strings.Repeat("x", MaxPluginEventBytes) + `"}`)},
		{Type: "mail", Data: json.RawMessage(`{` + strings.Repeat(" ", MaxPluginEventBytes) + `}`)},
	} {
		if input.Validate() == nil {
			t.Fatalf("accepted invalid event: %.100s", input.Data)
		}
	}
}

func TestPluginEventsBypassConversationWindowsAndWaitForCurrentRun(t *testing.T) {
	testEventsBypassConversationWindows(t, examplePluginEvent())
}

func testEventsBypassConversationWindows(t *testing.T, event PluginEvent) {
	synctest.Test(t, func(t *testing.T) {
		hooks := testHooks()
		admitted := make(chan PluginEvent, 3)
		started := make(chan WakeReason, 3)
		release := make(chan struct{})
		var turn uint64
		hooks.AcceptPlugin = func(_ context.Context, _ State, event PluginEvent) error { admitted <- event; return nil }
		hooks.Execute = func(_ context.Context, _ State, reason WakeReason) (Completed, error) {
			turn++
			started <- reason
			if turn == 1 {
				<-release
			}
			result := LegacyResult{WorkSummary: "Reviewed event", NextCheck: LegacyCheck{At: time.Now().Add(24 * time.Hour).Format(time.RFC3339Nano), Reason: "Later"}}
			return Completed{Turn: turn, CompletedAt: time.Now().UnixMilli(), LegacyResult: result}, nil
		}
		service, err := NewService(&memoryStorage{}, hooks)
		if err != nil {
			t.Fatal(err)
		}
		if receipt, err := service.Notify(event); err != nil || receipt.Accepted || receipt.Reason != "disabled" {
			t.Fatalf("disabled admission: %+v %v", receipt, err)
		}
		if err := service.Configure(true, mainID); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		service.state.NextCheck = &LegacyCheck{At: now.Add(24 * time.Hour).Format(time.RFC3339Nano), Reason: "Later"}
		service.state.LastRunStartedAt, service.state.LastCompletedAt = now.UnixMilli(), now.UnixMilli()
		if err := service.Changed(); err != nil {
			t.Fatal(err)
		}
		if receipt, err := service.Notify(event); err != nil || !receipt.Accepted {
			t.Fatalf("admission: %+v %v", receipt, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- service.Run(ctx) }()
		if reason := <-started; reason != PluginWake {
			t.Fatal(reason)
		}
		first := <-admitted
		if first.MessageID == "" || first.ReceivedAt == "" {
			t.Fatal("missing Host metadata")
		}
		var message struct {
			Role    string
			Source  PluginSource
			Content []struct{ Text string }
		}
		source, _ := json.Marshal(event.Source)
		if json.Unmarshal(first.Message(), &message) != nil || message.Role != "user" || message.Source != event.Source || !strings.Contains(message.Content[0].Text, string(source)) {
			t.Fatal("event lost its model-visible provenance")
		}
		if receipt, err := service.Notify(event); err != nil || !receipt.Accepted {
			t.Fatalf("busy admission: %+v %v", receipt, err)
		}
		synctest.Wait()
		select {
		case <-started:
			t.Fatal("concurrent run started")
		default:
		}
		close(release)
		if reason := <-started; reason != PluginWake {
			t.Fatal(reason)
		}
		if second := <-admitted; second.MessageID == first.MessageID {
			t.Fatal("events share a message id")
		}
		synctest.Wait()
		if turn != 2 || time.Since(now) != 0 {
			t.Fatalf("events waited for a window: turns=%d elapsed=%s", turn, time.Since(now))
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestPluginEventQueueIsBoundedAndCopiesCallerData(t *testing.T) {
	hooks := testHooks()
	hooks.AcceptPlugin = func(context.Context, State, PluginEvent) error { return nil }
	s, err := NewService(&memoryStorage{}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	event := examplePluginEvent()
	for range 64 {
		if receipt, err := s.Notify(event); err != nil || !receipt.Accepted {
			t.Fatalf("admission: %+v %v", receipt, err)
		}
	}
	event.Data[0] = '['
	if s.pendingEvents[0].Data[0] != '{' {
		t.Fatal("caller mutated admitted facts")
	}
	if receipt, err := s.Notify(examplePluginEvent()); err != nil || receipt.Accepted || receipt.Reason != "queue-full" {
		t.Fatalf("queue bound: %+v %v", receipt, err)
	}
}
