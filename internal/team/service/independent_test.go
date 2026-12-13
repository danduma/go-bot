package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

// Inject engine behavior through the generic interface, without Host knowledge.
type scenarioGateway struct {
	*fakeGateway
	scenarioMu sync.Mutex
	uncertain  bool
	hold       chan struct{}
}
type scenarioSession struct {
	*fakeSession
	gateway *scenarioGateway
}

func (g *scenarioGateway) Create(ctx context.Context, engine string, options enginebridge.SessionOptions) (enginebridge.Session, error) {
	s, err := g.fakeGateway.Create(ctx, engine, options)
	if err != nil {
		return nil, err
	}
	return &scenarioSession{s.(*fakeSession), g}, nil
}
func (g *scenarioGateway) Resume(ctx context.Context, ref enginebridge.SessionRef) (enginebridge.Session, error) {
	s, err := g.fakeGateway.Resume(ctx, ref)
	if err != nil {
		return nil, err
	}
	return &scenarioSession{s.(*fakeSession), g}, nil
}
func (s *scenarioSession) Submit(ctx context.Context, in enginebridge.Input) (enginebridge.RunRef, error) {
	trigger := ""
	for _, o := range in.Observations {
		if o.Author.Kind == "user" && len(o.Content) > 0 {
			trigger = o.Content[0].Text
		}
	}
	if trigger == "hold" {
		s.mu.Lock()
		s.gate = s.gateway.hold
		s.mu.Unlock()
	}
	ref, err := s.fakeSession.Submit(ctx, in)
	s.gateway.scenarioMu.Lock()
	defer s.gateway.scenarioMu.Unlock()
	if trigger == "uncertain" && s.gateway.uncertain {
		s.gateway.uncertain = false
		return enginebridge.RunRef{}, errors.New("engine admission outcome unavailable")
	}
	return ref, err
}
func (s *scenarioSession) mode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return contextIdentity(s.identity)
}
func (s *scenarioSession) Inspect(ctx context.Context, ref enginebridge.RunRef) (enginebridge.RunState, error) {
	state, err := s.fakeSession.Inspect(ctx, ref)
	if err == nil && state.Execution == "running" {
		switch s.mode() {
		case "waiting-input":
			state.Execution = "waiting_input"
		case "inspection-unavailable":
			return enginebridge.RunState{}, errors.New("engine inspection unavailable")
		}
	}
	return state, err
}
func scenarioService(t *testing.T) (*Service, *scenarioGateway) {
	t.Helper()
	store, err := files.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g := &scenarioGateway{fakeGateway: &fakeGateway{sessions: map[string]*fakeSession{}}, uncertain: true, hold: make(chan struct{})}
	s, err := New(context.Background(), store, g)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); store.Close() })
	return s, g
}
func twoBots(t *testing.T, s *Service, identity string) (st domain.State, a, b, group, private string) {
	t.Helper()
	st, err := s.Create(CreateInput{Name: "Team", Bots: []BotInput{{Name: "A", Identity: identity, EngineRef: "fake"}, {Name: "B", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	for id, bot := range st.Bots {
		if bot.Name == "A" {
			a = id
		} else {
			b = id
		}
	}
	group = groupOf(st)
	chat, err := s.CreateDirect(st.Team.ID, a)
	if err != nil {
		t.Fatal(err)
	}
	private = chat.ID
	return st, a, b, group, private
}
func postScenario(t *testing.T, s *Service, team, cid, text string, targets ...string) (domain.Message, []string) {
	t.Helper()
	m, ids, err := s.Post(team, cid, []domain.Block{{Type: "text", Text: text}}, targets)
	if err != nil {
		t.Fatal(err)
	}
	return m, ids
}
func scenarioInputs(g *scenarioGateway, r domain.Run) []enginebridge.Input {
	g.fakeGateway.mu.Lock()
	session := g.sessions[r.Ref.Session.Handle]
	g.fakeGateway.mu.Unlock()
	session.mu.Lock()
	defer session.mu.Unlock()
	return append([]enginebridge.Input{}, session.inputs...)
}

func TestBotQueuesAreIndependentAndOnlyEachBindingIsSerial(t *testing.T) {
	s, g := scenarioService(t)
	st, a, b, cid, private := twoBots(t, s, "")
	_, first := postScenario(t, s, st.Team.ID, cid, "hold", a)
	awaitRun(t, s, st.Team.ID, first[0], "running")
	queuedMessage, second := postScenario(t, s, st.Team.ID, cid, "A queued", a)
	_, other := postScenario(t, s, st.Team.ID, cid, "B independent", b)
	got := awaitRun(t, s, st.Team.ID, other[0], "completed")
	if got.Runs[first[0]].Status != "running" || got.Runs[second[0]].Status != "queued" {
		t.Fatal("same binding did not remain serial")
	}
	_, direct := postScenario(t, s, st.Team.ID, private, "private independent")
	got = awaitRun(t, s, st.Team.ID, direct[0], "completed")
	if got.Runs[first[0]].Ref.Session == got.Runs[direct[0]].Ref.Session {
		t.Fatal("group and private context were shared")
	}
	for _, o := range scenarioInputs(g, got.Runs[other[0]])[0].Observations {
		if o.Author.Kind == "bot" {
			t.Fatal("unpublished A output was delivered to B")
		}
	}
	close(g.hold)
	awaitRun(t, s, st.Team.ID, first[0], "completed")
	got = awaitRun(t, s, st.Team.ID, second[0], "completed")
	inputs := scenarioInputs(g, got.Runs[second[0]])
	foundQueued, foundB := false, false
	for _, o := range inputs[1].Observations {
		foundQueued = foundQueued || o.SourceRef == queuedMessage.ID
		foundB = foundB || o.Author.Kind == "bot" && o.Author.Label == "B"
		if len(o.Content) > 0 && strings.Contains(o.Content[0].Text, "private independent") {
			t.Fatal("private content leaked into group delta")
		}
	}
	if !foundQueued || !foundB {
		t.Fatalf("concurrent final skipped pending group messages: %+v", inputs[1])
	}
}

func TestUnconfirmedAdmissionDoesNotBlockOrHidePublishedMessagesFromOtherBot(t *testing.T) {
	s, g := scenarioService(t)
	st, a, b, cid, _ := twoBots(t, s, "")
	message, first := postScenario(t, s, st.Team.ID, cid, "uncertain", a)
	awaitRun(t, s, st.Team.ID, first[0], "unknown")
	_, next := postScenario(t, s, st.Team.ID, cid, "B independent", b)
	got := awaitRun(t, s, st.Team.ID, next[0], "completed")
	if got.Runs[first[0]].Status != "unknown" || got.Runs[first[0]].Ref != nil {
		t.Fatal("B changed A's unknown attempt")
	}
	input := scenarioInputs(g, got.Runs[next[0]])[0]
	found := false
	for _, o := range input.Observations {
		found = found || o.SourceRef == message.ID
		if o.Author.Kind == "bot" {
			t.Fatal("unpublished A reply entered B context")
		}
	}
	if !found {
		t.Fatal("engine admission incorrectly hid the accepted public user message")
	}
	for _, m := range got.Messages[cid] {
		if m.Sender.ID == a {
			t.Fatal("unknown attempt published a Bot reply")
		}
	}
}

func TestWaitingOrUninspectableBotDoesNotBlockOtherBot(t *testing.T) {
	for _, tc := range []struct{ mode, status string }{{"waiting-input", "waiting_input"}, {"inspection-unavailable", "unknown"}} {
		t.Run(tc.mode, func(t *testing.T) {
			s, _ := scenarioService(t)
			st, a, b, cid, _ := twoBots(t, s, tc.mode)
			_, first := postScenario(t, s, st.Team.ID, cid, "hold", a)
			awaitRun(t, s, st.Team.ID, first[0], tc.status)
			_, next := postScenario(t, s, st.Team.ID, cid, "B independent", b)
			got := awaitRun(t, s, st.Team.ID, next[0], "completed")
			if got.Runs[first[0]].Status != tc.status || got.Runs[first[0]].Ref == nil {
				t.Fatal("another binding changed the paused execution")
			}
		})
	}
}

func TestRestartWakesOtherBotAndResetResumesOwnQueuedRequests(t *testing.T) {
	s, g := scenarioService(t)
	st, a, b, cid, private := twoBots(t, s, "")
	_, direct := postScenario(t, s, st.Team.ID, private, "private before restart")
	awaitRun(t, s, st.Team.ID, direct[0], "completed")
	_, unknown := postScenario(t, s, st.Team.ID, cid, "uncertain", a)
	before := awaitRun(t, s, st.Team.ID, unknown[0], "unknown")
	oldBinding := before.Bindings[before.Runs[unknown[0]].BindingID]
	_, queued := postScenario(t, s, st.Team.ID, cid, "A after reset", a)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	var bRun string
	_, err := s.store.Update(st.Team.ID, func(st *domain.State) error {
		// Simulate a crash with another binding's durable queue not dispatched.
		bRun = enqueue(st, cid, []string{b}, []string{st.Messages[cid][0].ID})[0]
		r := st.Runs[queued[0]]
		r.BindingID, r.Epoch = oldBinding.ID, oldBinding.Epoch
		r.Delivery = &domain.Delivery{MessageIDs: []string{st.Messages[cid][0].ID}, MessageSeqs: []domain.Sequence{1}, HighWater: 1}
		st.Runs[r.ID] = r
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	root := s.store.Root()
	if err = s.store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := files.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := New(context.Background(), store, g)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { restarted.Close(); store.Close() }()
	got := awaitRun(t, restarted, st.Team.ID, bRun, "completed")
	if got.Runs[queued[0]].Status != "queued" || got.Runs[unknown[0]].Status != "unknown" {
		t.Fatal("unknown binding was automatically resubmitted")
	}
	if err = restarted.Reset(st.Team.ID, cid, a); err != nil {
		t.Fatal(err)
	}
	got = awaitRun(t, restarted, st.Team.ID, queued[0], "completed")
	if got.Runs[unknown[0]].SupersededBy != "context-reset" || got.Runs[queued[0]].Ref.Session == oldBinding.Session {
		t.Fatal("reset did not replace only the group execution context")
	}
	last := scenarioInputs(g, got.Runs[queued[0]])[0]
	foundB := false
	for _, o := range last.Observations {
		foundB = foundB || o.Author.Label == "B"
	}
	if !foundB {
		t.Fatal("queued delivery reused the old epoch's frozen plan")
	}
	_, afterPrivate := postScenario(t, restarted, st.Team.ID, private, "private after restart")
	got = awaitRun(t, restarted, st.Team.ID, afterPrivate[0], "completed")
	if got.Runs[afterPrivate[0]].Ref.Session != before.Runs[direct[0]].Ref.Session {
		t.Fatal("group reset replaced private context")
	}
}
