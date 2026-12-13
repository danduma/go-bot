package service

import (
	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"testing"
)

func TestExecutionNoticesAreLiveOnlyAndDoNotRepeatStoredFailures(t *testing.T) {
	s, _ := setupService(t)
	st, err := s.Create(CreateInput{Name: "Notices"})
	if err != nil {
		t.Fatal(err)
	}
	events, stop := s.Subscribe(st.Team.ID)
	defer stop()
	failure := func(st *domain.State) error {
		st.Runs["failed-run"] = domain.Run{ID: "failed-run", BotID: domain.CoordinatorID, ConversationID: groupOf(*st), Status: "failed", Error: "Model unavailable", Failure: enginebridge.Failure(nil, "model_unavailable", "Model unavailable")}
		return nil
	}
	if err := s.update(st.Team.ID, failure); err != nil {
		t.Fatal(err)
	}
	drain := func() []Event {
		var notices []Event
		for {
			select {
			case event := <-events:
				if event.Type == "execution.notice" {
					notices = append(notices, event)
				}
			default:
				return notices
			}
		}
	}
	notices := drain()
	if len(notices) != 1 || notices[0].RunID != "failed-run" || notices[0].Failure.Message != "Model unavailable" {
		t.Fatal(notices)
	}
	if err := s.update(st.Team.ID, failure); err != nil {
		t.Fatal(err)
	}
	if got := drain(); len(got) != 0 {
		t.Fatal("unchanged failure re-emitted", got)
	}
	if err := s.update(st.Team.ID, func(st *domain.State) error {
		st.Runs["cancelled-run"] = domain.Run{ID: "cancelled-run", BotID: domain.CoordinatorID, ConversationID: groupOf(*st), Status: "cancelled"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	notices = drain()
	if len(notices) != 1 || notices[0].Status != "cancelled" || notices[0].Failure != nil {
		t.Fatal(notices)
	}
	late, closeLate := s.Subscribe(st.Team.ID)
	defer closeLate()
	select {
	case event := <-late:
		t.Fatal("historical notification replayed", event)
	default:
	}
	loaded, _, err := s.Read(st.Team.ID)
	if err != nil || loaded.Runs["failed-run"].Failure == nil {
		t.Fatal("notification expiry must not remove execution facts", err)
	}
}
