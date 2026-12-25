//go:build sim

package assembly

import (
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/clock"
)

func TestSessionsAreCreatedOnTheSimulatedDate(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Cleanup(clock.Start(start))
	factory := NativeFactory{
		Storage: &nativeMemoryStorage{}, Builder: nativeTestBuilder{newContainerTestBuilder(t, t.TempDir())}, Model: &observingModel{},
		Provider: "test-provider", ModelID: "test-model", SystemPrompt: "Help with the user's task.",
		Limits: agent.Limits{MaxSteps: 2, MaxToolCalls: 2},
	}
	identity := NativeRuntimeIdentity{UserID: "alice", SessionID: "root-session", Workspace: "/workspace"}
	root, err := factory.Activate(t.Context(), identity)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if at := root.Session.Header().CreatedAt; at != start.UnixMilli() {
		t.Errorf("chat was created at %s", time.UnixMilli(at).UTC())
	}
	if err := clock.Advance(t.Context(), start.Add(24*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	factory.Storage, identity.SessionID = &nativeMemoryStorage{}, "later-session"
	later, err := factory.Activate(t.Context(), identity)
	if err != nil {
		t.Fatal(err)
	}
	defer later.Close()
	if at := later.Session.Header().CreatedAt; at != start.Add(24*time.Hour).UnixMilli() {
		t.Errorf("later chat was created at %s", time.UnixMilli(at).UTC())
	}
}
