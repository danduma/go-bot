package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"kami/harness/clock"
	sessionformat "kami/harness/session"
)

func connectorEvent() PluginEvent {
	return PluginEvent{EventInput: EventInput{Type: "connector.changes", Data: json.RawMessage(`{"connection":"synthetic","name":"Test mail","items":[{"id":"mail-1","title":"Review","kind":"added"}]}`)}, Source: PluginSource{Kind: "connector", ConnectionID: "synthetic"}}
}

func TestConnectorEventsBypassConversationWindowsAndWaitForCurrentRun(t *testing.T) {
	testEventsBypassConversationWindows(t, connectorEvent())
}

func connectorInbox(t *testing.T) (func(context.Context, State, PluginEvent) error, func(string) bool) {
	t.Helper()
	claims := &sessionformat.ProcessClaims{}
	store := sessionformat.FileStore{Root: t.TempDir(), ProjectCWD: t.TempDir(), Claim: claims.Acquire}
	header := sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: "connector-inbox", CreatedAt: clock.Now().UnixMilli(), CWD: store.ProjectCWD}
	journal, err := store.Create(t.Context(), header)
	if err != nil {
		t.Fatal(err)
	}
	live, err := sessionformat.NewLiveSession(header, journal)
	if err != nil {
		journal.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { live.Close() })
	accept := func(ctx context.Context, _ State, event PluginEvent) error {
		data, err := json.Marshal(map[string]any{"target": "next-turn", "start": len(live.Inbox().NextTurn), "inserted": []json.RawMessage{event.Message()}})
		if err != nil {
			return err
		}
		if _, err := live.Append(sessionformat.EventInput{Type: "agent/inbox/spliced", Data: data}); err != nil {
			return err
		}
		return live.Flush(ctx)
	}
	contains := func(id string) bool {
		artifact, err := store.ReadArtifact(t.Context(), header.ID)
		if err != nil {
			t.Error(err)
			return false
		}
		inbox, err := sessionformat.FoldInbox(artifact.Events)
		if err != nil {
			t.Error(err)
			return false
		}
		for _, raw := range inbox.NextTurn {
			var message struct{ ID string }
			if json.Unmarshal(raw, &message) == nil && message.ID == id {
				return true
			}
		}
		return false
	}
	return accept, contains
}

func TestConnectorReceiptAndTakenFollowInboxAcceptance(t *testing.T) {
	hooks := testHooks()
	accept, inDurableInbox := connectorInbox(t)
	acceptError := errors.New("inbox unavailable")
	hooks.AcceptPlugin = func(ctx context.Context, state State, event PluginEvent) error {
		if acceptError != nil {
			return acceptError
		}
		return accept(ctx, state, event)
	}
	var taken []string
	hooks.EventTaken = func(event PluginEvent) error {
		if !inDurableInbox(event.MessageID) {
			t.Fatal("acknowledged before durable admission")
		}
		taken = append(taken, event.MessageID)
		return nil
	}
	s, err := NewService(FileStorage{Path: filepath.Join(t.TempDir(), "proactive.json")}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	receipt, err := s.Notify(connectorEvent())
	if err != nil || !receipt.Accepted || receipt.MessageID == "" {
		t.Fatalf("connector receipt: %+v %v", receipt, err)
	}
	if len(taken) != 0 {
		t.Fatal("Notify acknowledged an in-memory event")
	}
	if err := s.runOnce(t.Context(), PluginWake); !errors.Is(err, acceptError) {
		t.Fatalf("inbox failure: %v", err)
	}
	if len(taken) != 0 || len(s.pendingEvents) != 1 {
		t.Fatal("failed admission lost its pending event")
	}
	acceptError = nil
	if err := s.runOnce(t.Context(), PluginWake); err != nil {
		t.Fatal(err)
	}
	if len(taken) != 1 || taken[0] != receipt.MessageID || len(s.pendingEvents) != 0 {
		t.Fatalf("taken=%v receipt=%+v pending=%d", taken, receipt, len(s.pendingEvents))
	}
}

func TestConnectorMessageHasConnectionProvenance(t *testing.T) {
	event := connectorEvent()
	event.MessageID = mainID
	var message struct {
		Source  map[string]string
		Content []struct{ Text string }
	}
	if err := json.Unmarshal(event.Message(), &message); err != nil {
		t.Fatal(err)
	}
	if len(message.Source) != 2 || message.Source["kind"] != "connector" || message.Source["connectionId"] != "synthetic" {
		t.Fatalf("source=%v", message.Source)
	}
	if !strings.Contains(message.Content[0].Text, "News from a connected account") || strings.Contains(message.Content[0].Text, "External plugin event") {
		t.Fatal(message.Content[0].Text)
	}
}

func TestConnectorRefusalsAndDisable(t *testing.T) {
	hooks := testHooks()
	hooks.AcceptPlugin = func(context.Context, State, PluginEvent) error { return nil }
	clears := 0
	hooks.Disabled = func() error { clears++; return nil }
	s, err := NewService(FileStorage{Path: filepath.Join(t.TempDir(), "proactive.json")}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.Notify(connectorEvent()); err != nil || receipt.Reason != "disabled" {
		t.Fatalf("disabled: %+v %v", receipt, err)
	}
	if err := s.Configure(true, ""); err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.Notify(connectorEvent()); err != nil || receipt.Reason != "not-ready" {
		t.Fatalf("not ready: %+v %v", receipt, err)
	}
	if err := s.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	for range 64 {
		if receipt, err := s.Notify(connectorEvent()); err != nil || !receipt.Accepted {
			t.Fatalf("admission: %+v %v", receipt, err)
		}
	}
	if receipt, err := s.Notify(connectorEvent()); err != nil || receipt.Reason != "queue-full" || receipt.MessageID != "" {
		t.Fatalf("queue full: %+v %v", receipt, err)
	}
	if err := s.Configure(false, ""); err != nil {
		t.Fatal(err)
	}
	if clears != 1 || len(s.pendingEvents) != 0 {
		t.Fatalf("clear calls=%d pending=%d", clears, len(s.pendingEvents))
	}
	// Reapplying disabled settings must also clear reports collected since then.
	if err := s.Configure(false, ""); err != nil || clears != 2 {
		t.Fatalf("reapplied disable: clears=%d err=%v", clears, err)
	}
}

func TestConnectorCallbackFailureRetainsSameMessageForRetry(t *testing.T) {
	hooks := testHooks()
	hooks.AcceptPlugin = func(context.Context, State, PluginEvent) error { return nil }
	failure := errors.New("connector store unavailable")
	hooks.EventTaken = func(PluginEvent) error { return failure }
	s, err := NewService(FileStorage{Path: filepath.Join(t.TempDir(), "proactive.json")}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	receipt, err := s.Notify(connectorEvent())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.runOnce(t.Context(), PluginWake); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if len(s.pendingEvents) != 1 || s.pendingEvents[0].MessageID != receipt.MessageID {
		t.Fatal("ack failure lost the retry identity")
	}
	failure = nil
	if err := s.runOnce(t.Context(), PluginWake); err != nil {
		t.Fatal(err)
	}
}

func TestConnectorEnvelopeLimitIncludesMetadata(t *testing.T) {
	event := connectorEvent()
	event.OccurredAt = time.Now().UTC().Format(time.RFC3339Nano)
	event.Data = json.RawMessage(`{"title":"` + strings.Repeat("x", MaxPluginEventBytes-20) + `"}`)
	if len(event.Data) >= MaxPluginEventBytes || event.EventInput.Validate() == nil {
		t.Fatal("event metadata must count toward the 32 KiB envelope")
	}
}

func TestConnectorDurableInboxRecoversAtSameTimestamp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		storage := FileStorage{Path: filepath.Join(t.TempDir(), "proactive.json")}
		hooks := testHooks()
		accept, inDurableInbox := connectorInbox(t)
		hooks.AcceptPlugin = accept
		taken := ""
		hooks.EventTaken = func(event PluginEvent) error { taken = event.MessageID; return nil }
		stopped := errors.New("stopped after inbox acceptance")
		hooks.Execute = func(context.Context, State, WakeReason) (Completed, error) { return Completed{}, stopped }
		s, err := NewService(storage, hooks)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Configure(true, mainID); err != nil {
			t.Fatal(err)
		}
		at := time.Now().UnixMilli()
		s.state.CompletedTurn = 1
		s.state.LastRunStartedAt, s.state.LastCompletedAt = at, at
		receipt, err := s.Notify(connectorEvent())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.runOnce(t.Context(), PluginWake); !errors.Is(err, stopped) || taken != receipt.MessageID {
			t.Fatalf("interrupt: err=%v taken=%q receipt=%+v", err, taken, receipt)
		}
		completed := Completed{Turn: 1, CompletedAt: at}
		hooks.Recover = func(context.Context, State) (*Completed, error) { return &completed, nil }
		runs := 0
		hooks.Execute = func(_ context.Context, _ State, reason WakeReason) (Completed, error) {
			if reason != RecoverWake {
				t.Errorf("wake=%s", reason)
			}
			if !inDurableInbox(receipt.MessageID) {
				t.Error("durable connector input missing after restart")
			}
			runs++
			return Completed{Turn: 2, CompletedAt: at}, nil
		}
		restarted, err := NewService(storage, hooks)
		if err != nil {
			t.Fatal(err)
		}
		if err := restarted.Configure(true, mainID); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- restarted.Run(ctx) }()
		synctest.Wait()
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if runs != 1 || restarted.Snapshot().CompletedTurn != 2 {
			t.Fatalf("recovery runs=%d state=%+v", runs, restarted.Snapshot())
		}
	})
}
