package service

import (
	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"testing"
)

func TestUserAttachmentRefsPassThroughWithoutTeamFileCollection(t *testing.T) {
	s, g := setupService(t)
	st, err := s.Create(CreateInput{Name: "Inputs", Bots: []BotInput{{Name: "Reader", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	bot := ""
	for id := range st.Bots {
		bot = id
	}
	cid := groupOf(st)
	ref := &enginebridge.ResourceRef{Handle: "opaque-upload-reference", Name: "notes.txt", MediaType: "text/plain", Size: 12}
	_, runs, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "file", Resource: ref}}, []string{bot})
	if err != nil {
		t.Fatal(err)
	}
	state := awaitRun(t, s, st.Team.ID, runs[0], "completed")
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, session := range g.sessions {
		session.mu.Lock()
		defer session.mu.Unlock()
		if len(session.inputs) != 1 || len(session.inputs[0].Observations) != 1 {
			t.Fatal(session.inputs)
		}
		blocks := session.inputs[0].Observations[0].Content
		if len(blocks) != 1 || blocks[0].Resource == nil || *blocks[0].Resource != *ref {
			t.Fatal(blocks)
		}
	}
	if *state.Messages[cid][0].Content[0].Resource != *ref {
		t.Fatal("Team changed attachment reference")
	}
}
