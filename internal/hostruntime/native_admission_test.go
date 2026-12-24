package hostruntime

import (
	"context"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/assembly"
)

// A message sent while the Agent prepares a turn has to wait for it. Reading
// the conversation must not, and Stop must still run the waiting message.
func TestNativeRuntimeReadsWhileAMessageWaitsForPreparation(t *testing.T) {
	ctx := context.Background()
	preparing, release := make(chan struct{}, 4), make(chan struct{})
	factory := nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, nativeRuntimeModel{})
	factory.ResolveTurnModel = func(context.Context) (agent.TurnModel, error) {
		preparing <- struct{}{}
		<-release
		return agent.TurnModel{Model: nativeRuntimeModel{}, Route: agent.ModelRoute{Provider: "test-provider", Model: "test-model"}}, nil
	}
	worker := &NativeRuntime{
		Factory:  factory,
		Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "session-admission", Workspace: "/workspace"},
	}
	if err := worker.Start(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.SubmitText(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	<-preparing
	submitted := make(chan error, 1)
	go func() {
		_, err := worker.SubmitText(ctx, "second")
		submitted <- err
	}()
	for worker.admission.TryLock() {
		worker.admission.Unlock()
		time.Sleep(time.Millisecond)
	}
	read := make(chan error, 1)
	go func() {
		_, err := worker.DurableEventsAfter(nil, 500)
		read <- err
	}()
	select {
	case err := <-read:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading the conversation waited for a message to be accepted")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- worker.Stop(ctx) }()
	close(release)
	for name, done := range map[string]chan error{"submit": submitted, "stop": stopped} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not finish", name)
		}
	}
	waitNativeTurn(t, worker, 2)
}

// The driver can find the inbox empty just before a message is accepted, and
// look at the stop request just after it. It must then read the inbox again.
func TestNativeRuntimeStopDrainsInputAcceptedAfterTheLastEmptyRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	worker := &NativeRuntime{
		Factory:  nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, nativeRuntimeModel{}),
		Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "session-late-input", Workspace: "/workspace"},
	}
	// Holding admission from before the start, as a submission does, parks the
	// driver right after its first empty read. The pause only lets it get there:
	// a slower machine makes this test weaker, never red.
	worker.admission.Lock()
	if err := worker.Start(ctx, false); err != nil {
		worker.admission.Unlock()
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	_, acceptErr := worker.live.Agent.AcceptText(ctx, "accepted before the stop")
	worker.kick()
	stopped := make(chan error, 1)
	go func() { stopped <- worker.Stop(ctx) }()
	for stopping := false; !stopping && ctx.Err() == nil; time.Sleep(time.Millisecond) {
		worker.mu.Lock()
		stopping = worker.stopping
		worker.mu.Unlock()
	}
	worker.admission.Unlock()
	if err := <-stopped; err != nil || acceptErr != nil {
		t.Fatalf("stop: %v, accept: %v", err, acceptErr)
	}
	if left := worker.live.Session.Inbox().NextTurn; len(left) != 0 {
		t.Fatalf("graceful stop left %d accepted messages unanswered", len(left))
	}
	waitNativeTurn(t, worker, 1)
}
