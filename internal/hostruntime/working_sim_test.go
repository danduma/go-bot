//go:build sim

package hostruntime

import (
	"testing"
	"time"

	"kami/harness/assembly"
	sessionformat "kami/harness/session"
)

// Observers of a finished turn can still add work, so the driver does not rest
// before they return. Nor does it rest when it was woken and has yet to look.
func TestNativeRuntimeRestsOnlyAfterTheTurnIsObserved(t *testing.T) {
	var worker *NativeRuntime
	observed := make(chan bool, 1)
	worker = &NativeRuntime{
		Factory:  nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, nativeRuntimeModel{}),
		Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "session-observed", Workspace: "/workspace"},
		TurnCommitted: func([]sessionformat.Event) {
			observed <- worker.rests()
		},
	}
	if err := worker.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	if _, err := worker.SubmitText(t.Context(), "hello"); err != nil {
		t.Fatal(err)
	}
	if <-observed {
		t.Error("the driver rested while its turn was being observed")
	}
	for deadline := time.Now().Add(5 * time.Second); !worker.rests(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the driver never came to rest")
		}
	}

	// A wake that the driver has not seen yet is work too.
	worker.admission.Lock() // The driver takes it after each empty read.
	worker.kick()
	busy := !worker.rests()
	worker.admission.Unlock()
	if !busy {
		t.Error("the driver rested although it had been woken")
	}
}
