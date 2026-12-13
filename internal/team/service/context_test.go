package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

func TestTeamPushesCompleteContextOnSaveWithoutSubmittingInput(t *testing.T) {
	s, gateway := setupService(t)
	st, err := s.Create(CreateInput{Name: "Design team", Bots: []BotInput{{Name: "Reviewer", Identity: "Review carefully.", EngineRef: "fake"}, {Name: "Writer", Identity: "Write clearly.", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	group := groupOf(st)
	a, b := "", ""
	for id, bot := range st.Bots {
		if bot.Name == "Reviewer" {
			a = id
		} else {
			b = id
		}
	}
	direct, err := s.CreateDirect(st.Team.ID, a)
	if err != nil {
		t.Fatal(err)
	}
	post := func(cid string, targets []string) domain.Run {
		t.Helper()
		_, ids, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: "Hello"}}, targets)
		if err != nil {
			t.Fatal(err)
		}
		return awaitRun(t, s, st.Team.ID, ids[0], "completed").Runs[ids[0]]
	}
	ag := post(group, []string{a})
	ap := post(direct.ID, nil)
	cg := post(group, nil)
	read := func(run domain.Run) (string, int) {
		t.Helper()
		gateway.mu.Lock()
		session := gateway.sessions[run.Ref.Session.Handle]
		gateway.mu.Unlock()
		session.mu.Lock()
		defer session.mu.Unlock()
		return session.identity.Text, len(session.inputs)
	}
	for _, run := range []domain.Run{ag, cg} {
		text, _ := read(run)
		for _, want := range []string{"Review carefully.", "Writer", "go-bot team skills get team-collaboration", `"self":`, `"members":`} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing part of complete context %q: %s", want, text)
			}
		}
		if strings.Contains(text, "rosterRevision") {
			t.Fatal("Team transaction counter leaked into standing context")
		}
	}
	if err = s.UpdateBot(st.Team.ID, a, BotInput{Name: "Senior reviewer", Identity: "Review security.", EngineRef: "fake"}); err != nil {
		t.Fatal(err)
	}
	for _, run := range []domain.Run{ag, ap, cg} {
		text, inputs := read(run)
		if !strings.Contains(text, "Senior reviewer") || !strings.Contains(text, "Review security.") || inputs != 1 {
			t.Fatalf("save did not update context, or submitted an input: %d %s", inputs, text)
		}
	}
	privateBefore, _ := read(ap)
	if strings.Contains(privateBefore, "Writer") || strings.Contains(privateBefore, "go-bot team") {
		t.Fatal("group context entered private session", privateBefore)
	}
	if err = s.UpdateBot(st.Team.ID, b, BotInput{Name: "Technical writer", Identity: "Write clearly.", EngineRef: "fake"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AddBot(st.Team.ID, BotInput{Name: "Tester", Identity: "Test behavior.", EngineRef: "fake"}); err != nil {
		t.Fatal(err)
	}
	for _, run := range []domain.Run{ag, cg} {
		text, inputs := read(run)
		if !strings.Contains(text, "Technical writer") || !strings.Contains(text, "Tester") || inputs != 1 {
			t.Fatal("roster update was not proactively delivered", text, inputs)
		}
	}
	privateAfter, inputs := read(ap)
	if privateAfter != privateBefore || inputs != 1 {
		t.Fatal("other member changes touched private context")
	}
	gateway.mu.Lock()
	created := gateway.created
	gateway.mu.Unlock()
	if created != 3 {
		t.Fatal("saving configuration created sessions for unstarted members", created)
	}
	before, _ := read(ag)
	post(group, []string{a})
	after, _ := read(ag)
	if after != before {
		t.Fatal("chat activity changed standing context")
	}
}

type orderedContextGateway struct {
	*fakeGateway
	started, release chan struct{}
	once             sync.Once
}
type orderedContextSession struct {
	enginebridge.Session
	gateway *orderedContextGateway
}

func (g *orderedContextGateway) Resume(ctx context.Context, ref enginebridge.SessionRef) (enginebridge.Session, error) {
	session, err := g.fakeGateway.Resume(ctx, ref)
	return &orderedContextSession{session, g}, err
}
func (s *orderedContextSession) UpdateContext(ctx context.Context, value enginebridge.SessionContext) error {
	if strings.Contains(value.Text, "BLOCKED_VERSION") {
		s.gateway.once.Do(func() { close(s.gateway.started); <-s.gateway.release })
	}
	return s.Session.UpdateContext(ctx, value)
}

func TestConcurrentSavesCannotOverwriteTheLatestContext(t *testing.T) {
	store, err := files.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	gateway := &orderedContextGateway{fakeGateway: &fakeGateway{sessions: map[string]*fakeSession{}}, started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-gateway.release:
		default:
			close(gateway.release)
		}
	}()
	s, err := New(t.Context(), store, gateway)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st, err := s.Create(CreateInput{Name: "Team", Bots: []BotInput{{Name: "A", Identity: "Initial", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	id := ""
	for key := range st.Bots {
		id = key
	}
	_, runs, err := s.Post(st.Team.ID, groupOf(st), []domain.Block{{Type: "text", Text: "Start"}}, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	run := awaitRun(t, s, st.Team.ID, runs[0], "completed").Runs[runs[0]]
	events, stop := s.Subscribe(st.Team.ID)
	defer stop()
	results := make(chan error, 2)
	go func() {
		results <- s.UpdateBot(st.Team.ID, id, BotInput{Name: "A", Identity: "BLOCKED_VERSION", EngineRef: "fake"})
	}()
	select {
	case <-gateway.started:
	case <-time.After(3 * time.Second):
		t.Fatal("first update did not reach the engine")
	}
	<-events // First save's durable change.
	go func() {
		results <- s.UpdateBot(st.Team.ID, id, BotInput{Name: "A", Identity: "LATEST_VERSION", EngineRef: "fake"})
	}()
	select {
	case <-events:
	case <-time.After(3 * time.Second):
		t.Fatal("second save did not commit")
	}
	close(gateway.release)
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("context updates did not complete")
		}
	}
	gateway.mu.Lock()
	session := gateway.sessions[run.Ref.Session.Handle]
	gateway.mu.Unlock()
	session.mu.Lock()
	text, inputs := session.identity.Text, len(session.inputs)
	session.mu.Unlock()
	if !strings.Contains(text, "LATEST_VERSION") || strings.Contains(text, "BLOCKED_VERSION") || inputs != 1 {
		t.Fatal("stale save overwrote current context or submitted another input", text, inputs)
	}
}

func TestContextUpdateDuringExecutionDoesNotStartAnotherInput(t *testing.T) {
	s, gateway := setupService(t)
	gateway.gate = make(chan struct{})
	st, err := s.Create(CreateInput{Name: "Team", Bots: []BotInput{{Name: "A", Identity: "First role", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	id := ""
	for botID := range st.Bots {
		id = botID
	}
	_, runs, err := s.Post(st.Team.ID, groupOf(st), []domain.Block{{Type: "text", Text: "Continue working"}}, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	run := awaitRun(t, s, st.Team.ID, runs[0], "running").Runs[runs[0]]
	if err = s.UpdateBot(st.Team.ID, id, BotInput{Name: "Renamed", Identity: "Second role", EngineRef: "fake"}); err != nil {
		t.Fatal(err)
	}
	gateway.mu.Lock()
	session := gateway.sessions[run.Ref.Session.Handle]
	gateway.mu.Unlock()
	session.mu.Lock()
	text, inputs := session.identity.Text, len(session.inputs)
	session.mu.Unlock()
	if !strings.Contains(text, "Second role") || !strings.Contains(text, "Renamed") || inputs != 1 {
		t.Fatal(text, inputs)
	}
	current, _, err := s.Read(st.Team.ID)
	if err != nil || current.Runs[run.ID].Status != "running" || len(current.Runs) != 1 {
		t.Fatal("context update changed execution", current.Runs, err)
	}
	close(gateway.gate)
	awaitRun(t, s, st.Team.ID, run.ID, "completed")
}

func TestCLIUsesOnePublicBotIDAndCustomSocketStaysInInstructions(t *testing.T) {
	s, _ := setupService(t)
	st, err := s.Create(CreateInput{Name: "CLI", Bots: []BotInput{{Name: "Reader", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	cid := groupOf(st)
	bot := ""
	for id := range st.Bots {
		bot = id
	}
	env := sessionEnvironment(st, cid, bot)
	if len(env) != 1 || env["GO_BOT_ID"] != bot {
		t.Fatal(env)
	}
	coordinator := sessionEnvironment(st, cid, domain.CoordinatorID)
	if len(coordinator) != 1 || coordinator["GO_BOT_ID"] != "coordinator:"+st.Team.ID {
		t.Fatal(coordinator)
	}
	value, err := sessionContext(st, cid, bot, "/tmp/team's socket.sock")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(value.Text, `--socket '/tmp/team'\''s socket.sock'`) {
		t.Fatal(value.Text)
	}
	direct, err := s.CreateDirect(st.Team.ID, bot)
	if err != nil {
		t.Fatal(err)
	}
	st, _, _ = s.Read(st.Team.ID)
	if len(sessionEnvironment(st, direct.ID, bot)) != 0 {
		t.Fatal("private session inherited group CLI identity")
	}
}
