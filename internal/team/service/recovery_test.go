package service

import (
	"context"
	"testing"
	"time"

	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

func directChat(t *testing.T, s *Service) (domain.State, string, string) {
	t.Helper()
	st, err := s.Create(CreateInput{Name: "Team", Bots: []BotInput{{Name: "A", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	for bot := range st.Bots {
		chat, err := s.CreateDirect(st.Team.ID, bot)
		if err != nil {
			t.Fatal(err)
		}
		return st, chat.ID, bot
	}
	return st, "", ""
}

func TestWorkerContinuesAfterStorageRecovers(t *testing.T) {
	first, _ := setupService(t)
	st, cid, bot := directChat(t, first)
	// The first store holds the Team lock, so every read here fails for now.
	store, err := files.Open(first.store.Root())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(context.Background(), store, &fakeGateway{sessions: map[string]*fakeSession{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); store.Close() })
	s.wake(st.Team.ID, cid, bot)
	time.Sleep(50 * time.Millisecond)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.store.Close(); err != nil {
		t.Fatal(err)
	}
	_, ids, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: "Hello"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	awaitRun(t, s, st.Team.ID, ids[0], "completed")
}

func TestWorkerDoesNotSubmitAgainWithoutAStoredReference(t *testing.T) {
	s, f := setupService(t)
	st, cid, bot := directChat(t, s)
	if err := s.update(st.Team.ID, func(st *domain.State) error {
		st.Runs["lost"] = domain.Run{ID: "lost", BotID: bot, ConversationID: cid, Status: "submitting"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.wake(st.Team.ID, cid, bot)
	run := awaitRun(t, s, st.Team.ID, "lost", "unknown").Runs["lost"]
	f.mu.Lock()
	defer f.mu.Unlock()
	if run.Failure == nil || run.Failure.Code != "submission_unconfirmed" || f.created != 0 {
		t.Fatalf("run = %+v, sessions = %d", run, f.created)
	}
}

func awaitState(t *testing.T, s *Service, team, failure string, ready func(domain.State) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st, _, err := s.Read(team)
		if err != nil {
			t.Fatal(err)
		}
		if ready(st) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(failure)
}
