package hostruntime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"go-bot/harness/agent"
	"go-bot/harness/assembly"
	"go-bot/harness/session"
	"go-bot/internal/testsupport/session"
)

// uncertainStore loses the outcome of one journal write, then works again.
type uncertainStore struct {
	*nativeRuntimeStore
	mu    sync.Mutex
	armed string
}

type uncertainJournal struct {
	sessionformat.EventJournal
	store *uncertainStore
}

func (s *uncertainStore) arm(eventType string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.armed = eventType
}

func (s *uncertainStore) CreateNative(ctx context.Context, header sessionformat.Header) (sessionformat.EventJournal, error) {
	journal, err := s.nativeRuntimeStore.CreateNative(ctx, header)
	return uncertainJournal{journal, s}, err
}

func (s *uncertainStore) OpenNative(ctx context.Context) (sessionformat.EventJournal, sessionformat.PhysicalArtifact, error) {
	journal, artifact, err := s.nativeRuntimeStore.OpenNative(ctx)
	return uncertainJournal{journal, s}, artifact, err
}

func (j uncertainJournal) Append(ctx context.Context, events []sessionformat.Event) error {
	j.store.mu.Lock()
	for _, event := range events {
		if event.Type == j.store.armed {
			j.store.armed = ""
			j.store.mu.Unlock()
			return errors.New("disk failed")
		}
	}
	j.store.mu.Unlock()
	return j.EventJournal.Append(ctx, events)
}

func evictionHost(t *testing.T, model agent.Model) (*NativeHost, *uncertainStore) {
	t.Helper()
	store := &uncertainStore{nativeRuntimeStore: &nativeRuntimeStore{}}
	workspace := t.TempDir()
	host := &NativeHost{UserID: "alice"}
	host.Build = func(id string, _ bool) (*NativeRuntime, error) {
		factory := nativeRuntimeTestFactory(t, store.nativeRuntimeStore, model)
		factory.Storage = store
		return &NativeRuntime{Factory: factory, Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: id, Workspace: workspace}}, nil
	}
	t.Cleanup(func() { _ = host.Close(context.Background()) })
	return host, store
}

func TestHostReopensSessionAfterUncertainWrite(t *testing.T) {
	for _, event := range []string{"turn/end", "agent/inbox/spliced"} {
		t.Run(event, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			host, store := evictionHost(t, nativeRuntimeModel{})
			first, err := host.Activate(ctx, "chat", false)
			if err != nil {
				t.Fatal(err)
			}
			store.arm(event)
			_, _ = first.SubmitText(ctx, "hello")
			select {
			case <-first.Done():
			case <-ctx.Done():
				t.Fatal("driver kept running after an uncertain write")
			}
			if current, ok := host.Session("chat"); ok && current == first {
				t.Fatal("Host still hands out the failed runtime")
			}
			second, err := host.Activate(ctx, "chat", true)
			if err != nil || second == first {
				t.Fatalf("Session did not reopen: %v", err)
			}
			if _, err := second.SubmitText(ctx, "again"); err != nil {
				t.Fatal(err)
			}
			nativeWaitFor(t, func() bool {
				activity, err := second.Activity()
				return err == nil && activity.Idle
			})
			if err := host.StopSession(ctx, "chat"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type cancelWaitingModel struct{ entered chan struct{} }

func (m cancelWaitingModel) Complete(ctx context.Context, _ []agent.Message, _ []agent.ToolSpec) (session.AssistantMessage, error) {
	m.entered <- struct{}{}
	<-ctx.Done()
	return session.AssistantMessage{}, ctx.Err()
}

func TestHostReleasesFailedSessionWithoutAnotherOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	model := cancelWaitingModel{make(chan struct{}, 4)}
	host, store := evictionHost(t, model)
	runtime, err := host.Activate(ctx, "chat", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.SubmitText(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	<-model.entered
	// The failing write comes from admission, while a turn is running.
	store.arm("agent/inbox/spliced")
	if _, err := runtime.SubmitText(ctx, "more"); !errors.Is(err, sessionformat.ErrV4UncertainWrite) {
		t.Fatalf("submit = %v", err)
	}
	nativeWaitFor(t, func() bool {
		sessions, _ := host.StreamSessions()
		activity, err := host.Activity()
		return len(sessions) == 0 && err == nil && activity.Idle
	})
}
