package nativehost

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	teamservice "go-bot/internal/team/service"
	teamfiles "go-bot/internal/team/store/files"
)

func TestTeamGroupAndPrivateSessionsStayIsolatedAcrossHostRestart(t *testing.T) {
	root := t.TempDir()
	model := &recordingModel{}
	store, err := teamfiles.Open(filepath.Join(root, "teams"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	e := testEngine(t, root, model)
	registry, err := enginebridge.NewRegistry(e)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := teamservice.New(context.Background(), store, registry)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { svc.Close() }()
	st, err := svc.Create(teamservice.CreateInput{Name: "Team", Bots: []teamservice.BotInput{{Name: "A", Identity: "identity-a", EngineRef: "native"}, {Name: "B", Identity: "identity-b", EngineRef: "native"}}})
	if err != nil {
		t.Fatal(err)
	}
	var a, b, group, private string
	for id, bot := range st.Bots {
		if bot.Name == "A" {
			a = id
		} else {
			b = id
		}
	}
	for id, c := range st.Conversations {
		if c.Kind == "group" {
			group = id
		}
		if c.Kind == "direct" && c.BotID == a {
			private = id
		}
	}
	chat, err := svc.CreateDirect(st.Team.ID, a)
	if err != nil {
		t.Fatal(err)
	}
	private = chat.ID
	post := func(cid, text string, targets []string) domain.Run {
		t.Helper()
		_, ids, err := svc.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: text}}, targets)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			view, _, err := svc.Read(st.Team.ID)
			if err != nil {
				t.Fatal(err)
			}
			r := view.Runs[ids[0]]
			if r.Status == "completed" {
				return r
			}
			if r.Terminal() {
				t.Fatalf("failed run: %+v", r)
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("run did not finish")
		return domain.Run{}
	}
	pr := post(private, "SECRET_PRIVATE_ONLY", nil)
	ag := post(group, "PUBLIC_GROUP_ALPHA", []string{a})
	bg := post(group, "PUBLIC_GROUP_BETA", []string{b})
	if pr.Ref.Session == ag.Ref.Session || ag.Ref.Session == bg.Ref.Session || pr.Ref.Session == bg.Ref.Session {
		t.Fatal("bindings share a session")
	}
	if err = svc.Close(); err != nil {
		t.Fatal(err)
	}
	if err = e.Host.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = teamfiles.Open(filepath.Join(root, "teams"))
	if err != nil {
		t.Fatal(err)
	}
	e = testEngine(t, root, model)
	registry, err = enginebridge.NewRegistry(e)
	if err != nil {
		t.Fatal(err)
	}
	svc, err = teamservice.New(context.Background(), store, registry)
	if err != nil {
		t.Fatal(err)
	}
	ag2 := post(group, "PUBLIC_GROUP_GAMMA", []string{a})
	pr2 := post(private, "PRIVATE_CONTINUE", nil)
	if ag.Ref.Session != ag2.Ref.Session || pr.Ref.Session != pr2.Ref.Session {
		t.Fatal("restart replaced a binding")
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	if len(model.calls) != 5 {
		t.Fatalf("unexpected model calls: %d", len(model.calls))
	}
	for i, call := range model.calls {
		var text strings.Builder
		for _, m := range call {
			text.WriteString(m.Content)
			text.WriteByte('\n')
		}
		content := text.String()
		if i == 0 || i == 4 {
			if !strings.Contains(content, "SECRET_PRIVATE_ONLY") || strings.Contains(content, "PUBLIC_GROUP_") {
				t.Fatalf("private context crossed at call %d: %s", i, content)
			}
		} else if strings.Contains(content, "SECRET_PRIVATE_ONLY") || strings.Contains(content, "PRIVATE_CONTINUE") {
			t.Fatalf("private content entered group at call %d", i)
		}
		if i == 3 && strings.Count(content, "PUBLIC_GROUP_ALPHA") != 1 {
			t.Fatal("old group observation was resent after restart")
		}
	}
}

func TestTeamConcurrentBoundaryInputsDeliverEachPublicMessageOnce(t *testing.T) {
	root := t.TempDir()
	model := &boundaryModel{started: make(chan struct{}), release: make(chan struct{})}
	engine := testEngine(t, root, model)
	registry, _ := enginebridge.NewRegistry(engine)
	store, err := teamfiles.Open(filepath.Join(root, "teams"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc, err := teamservice.New(t.Context(), store, registry)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	st, err := svc.Create(teamservice.CreateInput{Name: "Boundary QA", Bots: []teamservice.BotInput{{Name: "Member", EngineRef: "native"}}})
	if err != nil {
		t.Fatal(err)
	}
	var bot, group string
	for id := range st.Bots {
		bot = id
	}
	for id := range st.Conversations {
		group = id
	}
	post := func(text string) string {
		t.Helper()
		_, ids, err := svc.Post(st.Team.ID, group, []domain.Block{{Type: "text", Text: text}}, []string{bot})
		if err != nil {
			t.Fatal(err)
		}
		return ids[0]
	}
	post("BOUNDARY_FIRST")
	select {
	case <-model.started:
	case <-time.After(3 * time.Second):
		t.Fatal("model did not start")
	}
	second := post("BOUNDARY_SECOND_UNIQUE")
	third := post("BOUNDARY_THIRD_UNIQUE")
	deadline := time.Now().Add(3 * time.Second)
	delivered := false
	for time.Now().Before(deadline) {
		view, _, _ := svc.Read(st.Team.ID)
		if view.Runs[second].Ingress != nil && view.Runs[third].Ingress != nil {
			delivered = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(model.release)
	if !delivered {
		t.Fatal("running inputs were not delivered")
	}
	deadline = time.Now().Add(3 * time.Second)
	completed := false
	for time.Now().Before(deadline) {
		view, _, _ := svc.Read(st.Team.ID)
		if view.Runs[third].Status == "completed" {
			publicReplies := 0
			for _, m := range view.Messages[group] {
				if m.Sender.Kind == "bot" {
					publicReplies++
				}
			}
			if publicReplies != 1 {
				t.Fatal("same engine turn produced multiple public replies", publicReplies)
			}
			completed = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !completed {
		t.Fatal("boundary deliveries did not settle")
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	var input strings.Builder
	for _, message := range model.calls[len(model.calls)-1] {
		input.WriteString(message.Content)
	}
	for _, marker := range []string{"BOUNDARY_SECOND_UNIQUE", "BOUNDARY_THIRD_UNIQUE"} {
		if count := strings.Count(input.String(), marker); count != 1 {
			t.Fatal("public input duplicated or missing", marker, count)
		}
	}
}
