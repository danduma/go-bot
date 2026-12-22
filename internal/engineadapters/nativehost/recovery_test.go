package nativehost

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/harness/assembly"
	sessionformat "go-bot/harness/session"
	"go-bot/internal/hostruntime"
	"go-bot/internal/team/domain"
	teamservice "go-bot/internal/team/service"
	teamfiles "go-bot/internal/team/store/files"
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

func TestTeamRunSettlesAndContinuesAfterUncertainJournalWrite(t *testing.T) {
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
	store, err := teamfiles.Open(filepath.Join(root, "teams"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	registry, err := enginebridge.NewRegistry(e)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := teamservice.New(t.Context(), store, registry)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	st, err := svc.Create(teamservice.CreateInput{Name: "Team", Bots: []teamservice.BotInput{{Name: "A", EngineRef: "native"}}})
	if err != nil {
		t.Fatal(err)
	}
	var bot string
	for id := range st.Bots {
		bot = id
	}
	chat, err := svc.CreateDirect(st.Team.ID, bot)
	if err != nil {
		t.Fatal(err)
	}
	settle := func(text string) domain.Run {
		t.Helper()
		_, ids, err := svc.Post(st.Team.ID, chat.ID, []domain.Block{{Type: "text", Text: text}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			view, _, err := svc.Read(st.Team.ID)
			if err != nil {
				t.Fatal(err)
			}
			if run := view.Runs[ids[0]]; run.Terminal() {
				return run
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("run never settled")
		return domain.Run{}
	}
	if run := settle("first"); run.Status != "failed" {
		t.Fatalf("interrupted run = %+v", run)
	}
	if run := settle("second"); run.Status != "completed" {
		t.Fatalf("next run = %+v", run)
	}
}
