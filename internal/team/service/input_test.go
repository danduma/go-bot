package service

import (
	"testing"

	"go-bot/internal/team/domain"
)

func TestGroupMessagesKeepMentionsAndReferencesDoNotRepeatBody(t *testing.T) {
	st := domain.NewState(domain.Team{})
	st.Conversations["group"] = domain.Conversation{ID: "group", Kind: "group"}
	st.Bots["a"] = domain.Bot{ID: "a", Name: "Reviewer", Active: true}
	st.Messages["group"] = []domain.Message{{ID: "message", Sender: domain.Sender{Kind: "user", Name: "You"}, Targets: []string{"a"}, Content: []domain.Block{{Type: "text", Text: "@Reviewer inspect this."}}}}
	run := domain.Run{ConversationID: "group", Triggers: []string{"message"}, Delivery: &domain.Delivery{MessageIDs: []string{"message"}}}
	s := &Service{}
	in, err := s.input("team", st, run, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Observations) != 1 {
		t.Fatal(in)
	}
	o := in.Observations[0]
	if o.Author.Label != "User" || len(o.Mentions) != 1 || o.Mentions[0].ID != "a" || o.Mentions[0].Label != "Reviewer" || o.Content[0].Text != "@Reviewer inspect this." {
		t.Fatalf("mention metadata or original message was lost: %+v", o)
	}
	// An earlier input already carries this body. Only a reference is needed,
	// retaining the original identity and mention facts, without a new task.
	run.Delivery.MessageIDs = nil
	in, err = s.input("team", st, run, nil)
	if err != nil || len(in.Observations) != 1 || len(in.Observations[0].Content) != 0 || in.Observations[0].SourceRef != "message" || len(in.Observations[0].Mentions) != 1 {
		t.Fatalf("reference repeated or lost the original message: %+v %v", in, err)
	}
	st.Conversations["group"] = domain.Conversation{ID: "group", Kind: "direct", BotID: "a"}
	run.Delivery.MessageIDs = []string{"message"}
	in, err = s.input("team", st, run, nil)
	if err != nil || len(in.Observations[0].Mentions) != 0 {
		t.Fatal("private recipient was converted into a group mention", in, err)
	}
}
