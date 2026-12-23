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
