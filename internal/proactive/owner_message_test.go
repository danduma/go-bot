package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// A message is safe once it is taken. What fails is tried again later, also by the next
// Host, and what is done is not repeated.
func TestAMessageToTheOwnerIsBroughtUntilItIsThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var steps []string
		var failing error
		hooks := testHooks()
		hooks.Deliver = func(_ context.Context, state State, m OwnerMessage) (OwnerMessage, Delivery, error) {
			if state.MainSessionID != mainID {
				t.Error("wrong main chat")
			}
			if failing != nil {
				steps = append(steps, "failed")
				return m, DeliveryWaits, failing
			}
			if m.Chat != "" {
				steps = append(steps, "topic")
				m.Chat = ""
				return m, DeliveryMoved, nil
			}
			steps = append(steps, "main")
			return m, DeliveryDone, nil
		}
		store := &memoryStorage{}
		start := func() (*Service, func()) {
			s, err := NewService(store, hooks)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- s.Run(ctx) }()
			synctest.Wait()
			return s, func() {
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
		}
		s, stop := start()
		message := OwnerMessage{ID: "one", Text: "Useful finding", Chat: "travel", Important: true}
		if _, err := s.MessageOwner(t.Context(), message); err == nil {
			t.Fatal("taken while background work is off")
		}
		if err := s.Configure(true, mainID); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if news, err := s.MessageOwner(t.Context(), message); err != nil || news != "" {
				t.Fatal(news, err)
			}
			synctest.Wait()
		}
		if !slices.Equal(steps, []string{"topic", "main"}) || len(s.Snapshot().Messages) != 0 {
			t.Fatalf("%v %+v", steps, s.Snapshot())
		}

		steps, failing = nil, errors.New("the chat cannot be opened")
		message.ID = "two"
		if _, err := s.MessageOwner(t.Context(), message); err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Minute) // At once, after one minute and after three.
		synctest.Wait()
		if len(steps) != 3 {
			t.Fatalf("tried %d times", len(steps))
		}
		stop()
		steps, failing = nil, nil
		s, stop = start()
		if len(steps) != 0 {
			t.Fatalf("%v before the settings are known", steps)
		}
		if err := s.Configure(true, mainID); err != nil { // The Controller does this after each start.
			t.Fatal(err)
		}
		synctest.Wait()
		if !slices.Equal(steps, []string{"topic", "main"}) || len(s.Snapshot().Messages) != 0 {
			t.Fatalf("%v %+v", steps, s.Snapshot())
		}
		stop()
	})
}

// While background work is off nothing is tried, not even what was due. Switching it on
// tries at once and goes on where the message was.
func TestAMessageToTheOwnerWaitsWhileBackgroundWorkIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s *Service
		var steps []string
		configure := func(on bool) {
			if err := s.Configure(on, mainID); err != nil {
				t.Error(err)
			}
		}
		failing := errors.New("the chat cannot be opened")
		hooks := testHooks()
		turn := uint64(0)
		hooks.Execute = func(context.Context, State, WakeReason) (Completed, error) {
			turn++
			return Completed{Turn: turn, CompletedAt: time.Now().UnixMilli()}, nil
		}
		hooks.Deliver = func(_ context.Context, _ State, m OwnerMessage) (OwnerMessage, Delivery, error) {
			switch {
			case failing != nil:
				steps = append(steps, "failed")
				return m, DeliveryWaits, failing
			case m.Chat != "":
				steps, m.Chat = append(steps, "topic"), ""
				configure(false) // Between the two halves.
				return m, DeliveryMoved, nil
			}
			steps = append(steps, "main")
			return m, DeliveryDone, nil
		}
		s, err := NewService(&memoryStorage{}, hooks)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()
		configure(true)
		if _, err := s.MessageOwner(t.Context(), OwnerMessage{ID: "one", Text: "Useful finding", Chat: "travel", Important: true}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		expect := func(want ...string) {
			t.Helper()
			synctest.Wait()
			if !slices.Equal(steps, want) {
				t.Fatalf("%v, not %v", steps, want)
			}
		}
		expect("failed")
		configure(false)
		time.Sleep(time.Hour)
		s.Delivered()
		expect("failed")
		configure(true)
		expect("failed", "failed")
		configure(false)
		failing = nil
		configure(true) // Does not wait for the next try.
		expect("failed", "failed", "topic")
		time.Sleep(time.Hour)
		s.Delivered()
		expect("failed", "failed", "topic")
		configure(true)
		expect("failed", "failed", "topic", "main")
		if left := s.Snapshot().Messages; len(left) != 0 {
			t.Fatalf("%+v", left)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestNewsComesBeforeAMessageAndStorageFailuresAreTold(t *testing.T) {
	hooks := testHooks()
	news := "Ada has her answer."
	hooks.Deliver = func(_ context.Context, _ State, m OwnerMessage) (OwnerMessage, Delivery, error) {
		return m, DeliveryDone, nil
	}
	hooks.PrepareMessage = func(context.Context, *OwnerMessage) (string, error) { return news, nil }
	store := &brokenStorage{}
	s, err := NewService(store, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Configure(true, mainID); err != nil {
		t.Fatal(err)
	}
	tell := s.Tools()[1]
	raw := json.RawMessage(`{"text":"Ada waits.","important":false,"chance":0.4,"reason":"She asked twice."}`)
	if out, err := tell.Execute(t.Context(), raw); err != nil || out != news || len(s.Snapshot().Messages) != 0 {
		t.Fatal(out, err)
	}
	news, store.err = "", errors.New("the disk is full")
	if _, err := tell.Execute(t.Context(), raw); err == nil || len(s.Snapshot().Messages) != 0 {
		t.Fatal("a message that is not saved was accepted")
	}
	store.err = nil
	if out, err := tell.Execute(t.Context(), raw); err != nil || !strings.Contains(out, `"accepted":true`) || len(s.Snapshot().Messages) != 1 {
		t.Fatal(out, err)
	}
}

type brokenStorage struct {
	memoryStorage
	err error
}

func (f *brokenStorage) Save(state State) error {
	if f.err != nil {
		return f.err
	}
	return f.memoryStorage.Save(state)
}

func TestTheToolsThatWriteToTheOwnerCheckTheirArguments(t *testing.T) {
	s, err := NewService(&memoryStorage{}, testHooks())
	if err != nil {
		t.Fatal(err)
	}
	tools := s.Tools()
	if tools[1].Spec().Name != "message_owner" || tools[2].Spec().Name != "stay_quiet" {
		t.Fatal("wrong tools")
	}
	for _, raw := range []string{`{"text":"x","chance":0.5,"reason":"y"}`, `{"text":"x","important":true,"reason":"y"}`, `{"text":" ","important":true,"chance":0.5,"reason":"y"}`, `{"text":"x","important":true,"chance":20,"reason":"y"}`, `{"message":"x"}`} {
		if tools[1].Validate(json.RawMessage(raw)) == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if err := tools[2].Validate(json.RawMessage(`{"items":[{"item":"newsletter"}]}`)); err == nil {
		t.Error("an item without a chance was accepted")
	}
	if _, err := tools[2].Execute(t.Context(), json.RawMessage(`{"items":[{"item":"newsletter","chance":0.02}]}`)); err != nil {
		t.Fatal(err)
	}
}
