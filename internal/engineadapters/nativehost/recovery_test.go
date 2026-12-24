package nativehost

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/harness/assembly"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
)

// lostTurnEnd fails the first turn/end write without a confirmed rollback.
type lostTurnEnd struct {
	assembly.NativeStorage
	lost *atomic.Bool
}

type lostTurnEndJournal struct {
	sessionformat.EventJournal
	lost *atomic.Bool
}

func (s lostTurnEnd) CreateNative(ctx context.Context, header sessionformat.Header) (sessionformat.EventJournal, error) {
	journal, err := s.NativeStorage.CreateNative(ctx, header)
	return lostTurnEndJournal{journal, s.lost}, err
}

func (s lostTurnEnd) OpenNative(ctx context.Context) (sessionformat.EventJournal, sessionformat.PhysicalArtifact, error) {
	journal, artifact, err := s.NativeStorage.OpenNative(ctx)
	return lostTurnEndJournal{journal, s.lost}, artifact, err
}

func (j lostTurnEndJournal) Append(ctx context.Context, events []sessionformat.Event) error {
	for _, event := range events {
		if event.Type == "turn/end" && j.lost.CompareAndSwap(false, true) {
			return errors.New("disk failed")
		}
	}
	return j.EventJournal.Append(ctx, events)
}

func TestRunSettlesAndContinuesAfterUncertainJournalWrite(t *testing.T) {
	root := t.TempDir()
	e := testEngine(t, root, &recordingModel{})
	build, lost := e.Host.Build, &atomic.Bool{}
	e.Host.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err == nil {
			runtime.Factory.Storage = lostTurnEnd{runtime.Factory.Storage, lost}
		}
		return runtime, err
	}
	ctx := t.Context()
	s, err := e.Create(ctx, enginebridge.SessionOptions{Scope: "channel"})
	if err != nil {
		t.Fatal(err)
	}
	settle := func(text string) enginebridge.RunState {
		t.Helper()
		ref, err := s.Submit(ctx, textInput(text))
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			state, err := s.Inspect(ctx, ref)
			// The failed write closed the session, so its owner reopens it.
			if enginebridge.Code(err) == "session_unavailable" {
				if s, err = e.Resume(ctx, s.Ref()); err == nil {
					continue
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if state.Terminal() {
				return state
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("run never settled")
		return enginebridge.RunState{}
	}
	if state := settle("first"); state.Execution != "failed" {
		t.Fatalf("interrupted run = %+v", state)
	}
	if state := settle("second"); state.Execution != "completed" {
		t.Fatalf("next run = %+v", state)
	}
}
