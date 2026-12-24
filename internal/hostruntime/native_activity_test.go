package hostruntime

import (
	"testing"
	"time"

	"kami/harness/assembly"
	sessionformat "kami/harness/session"
)

// Observers of a finished turn can still add work, so the Session is not idle
// before they return. It is not idle between admission and the driver either.
func TestNativeRuntimeIsBusyUntilTheTurnIsObserved(t *testing.T) {
	var worker *NativeRuntime
	observed := make(chan bool, 1)
	worker = &NativeRuntime{
		Factory:  nativeRuntimeTestFactory(t, &nativeRuntimeStore{}, nativeRuntimeModel{}),
		Identity: assembly.NativeRuntimeIdentity{UserID: "alice", SessionID: "session-observed", Workspace: "/workspace"},
		TurnCommitted: func([]sessionformat.Event) {
			activity, err := worker.Activity()
			if err != nil {
				t.Error(err)
			}
			observed <- activity.Idle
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
		t.Error("the Session was idle while its turn was being observed")
	}
	idle := func() bool {
		activity, err := worker.Activity()
		if err != nil {
			t.Fatal(err)
		}
		return activity.Idle
	}
	for deadline := time.Now().Add(5 * time.Second); !idle(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the Session never became idle")
		}
	}

	// A wake that the driver has not seen yet is work too.
	worker.admission.Lock() // The driver takes it after each empty read.
	worker.kick()
	busy := !idle()
	worker.admission.Unlock()
	if !busy {
		t.Error("the Session was idle although it had been woken")
	}
}
