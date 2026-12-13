package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

type fakeGateway struct {
	mu       sync.Mutex
	sessions map[string]*fakeSession
	created  int
	gate     chan struct{}
	pending  bool
}

func (f *fakeGateway) Engines() []enginebridge.EngineDescriptor {
	return []enginebridge.EngineDescriptor{{ID: "fake", Kind: "fake", Version: 1, Features: enginebridge.Features{Resume: true, Inspect: true, Context: true}}}
}
func (f *fakeGateway) Create(_ context.Context, _ string, options enginebridge.SessionOptions) (enginebridge.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created++
	ref := enginebridge.SessionRef{Version: 1, EngineRef: "fake", Handle: fmt.Sprint(f.created)}
	s := &fakeSession{ref: ref, identity: options.Context, inputs: []enginebridge.Input{}, states: map[string]enginebridge.RunState{}}
	s.gate = f.gate
	s.pending = f.pending
	f.sessions[ref.Handle] = s
	return s, nil
}
func (f *fakeGateway) Resume(_ context.Context, ref enginebridge.SessionRef) (enginebridge.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[ref.Handle]
	if s == nil {
		return nil, enginebridge.NewError("session_unavailable", "missing fake session")
	}
	return s, nil
}

type fakeSession struct {
	mu          sync.Mutex
	ref         enginebridge.SessionRef
	identity    enginebridge.SessionContext
	inputs      []enginebridge.Input
	states      map[string]enginebridge.RunState
	gate        chan struct{}
	pending     bool
	cancelCalls int
}

func (s *fakeSession) Ref() enginebridge.SessionRef { return s.ref }
func (s *fakeSession) UpdateContext(_ context.Context, in enginebridge.SessionContext) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.identity = in
	return nil
}
func (s *fakeSession) Submit(_ context.Context, in enginebridge.Input) (enginebridge.RunRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inputs = append(s.inputs, in)
	id := fmt.Sprint(len(s.inputs))
	s.states[id] = enginebridge.RunState{Admission: "accepted", Context: "applied", Execution: "running"}
	if s.pending {
		s.states[id] = enginebridge.RunState{Admission: "accepted", Context: "pending", Execution: "queued"}
	}
	return enginebridge.RunRef{Session: s.ref, Handle: id}, nil
}
func (s *fakeSession) Inspect(_ context.Context, ref enginebridge.RunRef) (enginebridge.RunState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.states[ref.Handle]
	if state.Execution == "queued" {
		select {
		case <-s.gate:
			state.Context = "applied"
			state.Execution = "completed"
			state.ResultAvailable = true
		default:
		}
	}
	if state.Execution == "running" {
		if s.gate != nil {
			select {
			case <-s.gate:
				state.Execution = "completed"
				state.ResultAvailable = true
			default:
			}
		} else {
			state.Execution = "completed"
			state.ResultAvailable = true
		}
	}
	return state, nil
}
func (s *fakeSession) Result(_ context.Context, ref enginebridge.RunRef) (enginebridge.FinalOutput, error) {
	return enginebridge.FinalOutput{ID: "final-" + ref.Handle, Content: []enginebridge.ContentBlock{{Type: "text", Text: "done"}}}, nil
}
func (s *fakeSession) Subscribe(context.Context, enginebridge.RunRef) (enginebridge.Subscription, error) {
	return enginebridge.Subscription{}, nil
}
func (s *fakeSession) Cancel(_ context.Context, ref enginebridge.RunRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.states[ref.Handle]
	state.Execution = "cancelled"
	s.states[ref.Handle] = state
	s.cancelCalls++
	return nil
}
func (*fakeSession) PendingInteractions(context.Context, enginebridge.RunRef) ([]enginebridge.Interaction, error) {
	return nil, nil
}
func (*fakeSession) Answer(context.Context, enginebridge.RunRef, enginebridge.InteractionAnswer) error {
	return nil
}
func setupService(t *testing.T) (*Service, *fakeGateway) {
	t.Helper()
	store, err := files.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeGateway{sessions: map[string]*fakeSession{}}
	s, err := New(context.Background(), store, f, WithCoordinator(func(ctx context.Context, _, _ string, ref *enginebridge.SessionRef, options enginebridge.SessionOptions) (enginebridge.Session, error) {
		if ref != nil {
			return f.Resume(ctx, *ref)
		}
		return f.Create(ctx, "fake", options)
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); store.Close() })
	return s, f
}
func awaitRun(t *testing.T, s *Service, team, id, status string) domain.State {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st, _, err := s.Read(team)
		if err != nil {
			t.Fatal(err)
		}
		if st.Runs[id].Status == status {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	st, _, _ := s.Read(team)
	t.Fatalf("run did not become %s: %+v", status, st.Runs[id])
	return st
}
func groupOf(st domain.State) string {
	for id, c := range st.Conversations {
		if c.Kind == "group" {
			return id
		}
	}
	return ""
}
func TestPersistentBindingsAndIncrementalGroupDelivery(t *testing.T) {
	s, f := setupService(t)
	st, err := s.Create(CreateInput{Name: "Team", Bots: []BotInput{{Name: "A", Identity: "Review", EngineRef: "fake"}, {Name: "B", Identity: "Check", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	a, b := "", ""
	direct := ""
	for id, bot := range st.Bots {
		if bot.Name == "A" {
			a = id
		} else {
			b = id
		}
	}
	chat, err := s.CreateDirect(st.Team.ID, a)
	if err != nil {
		t.Fatal(err)
	}
	direct = chat.ID
	group := groupOf(st)
	post := func(cid, text string, targets []string) string {
		t.Helper()
		_, ids, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: text}}, targets)
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) != 1 {
			t.Fatal(ids)
		}
		awaitRun(t, s, st.Team.ID, ids[0], "completed")
		return ids[0]
	}
	first := post(group, "A first", []string{a})
	post(group, "B check", []string{b})
	third := post(group, "A summarize", []string{a})
	post(direct, "private", nil)
	current, _, _ := s.Read(st.Team.ID)
	if current.Runs[first].Ref.Session != current.Runs[third].Ref.Session {
		t.Fatal("group context was recreated")
	}
	f.mu.Lock()
	if f.created != 3 {
		t.Fatalf("expected separate A group, B group, A private sessions; got %d", f.created)
	}
	session := f.sessions[current.Runs[third].Ref.Session.Handle]
	f.mu.Unlock()
	session.mu.Lock()
	defer session.mu.Unlock()
	if len(session.inputs) != 2 || len(session.inputs[1].Observations) != 3 {
		t.Fatalf("resent history or missed delta: %+v", session.inputs)
	}
	for _, o := range session.inputs[1].Observations {
		if o.SourceRef == current.Messages[group][0].ID || o.SourceRef == current.Messages[group][1].ID {
			t.Fatal("replayed known observation")
		}
	}
}
func TestDynamicBotAndIdentityRemainUpperData(t *testing.T) {
	s, _ := setupService(t)
	st, err := s.Create(CreateInput{Name: "Team"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := s.AddBot(st.Team.ID, BotInput{Name: "Writer", Identity: "A plain user supplied string", EngineRef: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	got, _, _ := s.Read(st.Team.ID)
	if got.Bots[bot.ID].Identity != bot.Identity || len(got.Conversations) != 1 {
		t.Fatal("unexpected private conversation created with member")
	}
	if len(got.Conversations[groupOf(got)].BotIDs) != 1 {
		t.Fatal("Bot was not added to team group")
	}
}

func TestConcurrentGroupMessageIsNotSkippedByOwnFinal(t *testing.T) {
	s, f := setupService(t)
	f.gate = make(chan struct{})
	st, err := s.Create(CreateInput{Name: "Team", Bots: []BotInput{{Name: "A", Identity: "identity", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	cid := groupOf(st)
	var botID string
	for id := range st.Bots {
		botID = id
	}
	_, runs, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: "first task"}}, []string{botID})
	if err != nil {
		t.Fatal(err)
	}
	awaitRun(t, s, st.Team.ID, runs[0], "running")
	missed, _, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: "arrived during execution"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	close(f.gate)
	awaitRun(t, s, st.Team.ID, runs[0], "completed")
	_, next, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: "continue"}}, []string{botID})
	if err != nil {
		t.Fatal(err)
	}
	got := awaitRun(t, s, st.Team.ID, next[0], "completed")
	f.mu.Lock()
	session := f.sessions[got.Runs[next[0]].Ref.Session.Handle]
	f.mu.Unlock()
	session.mu.Lock()
	defer session.mu.Unlock()
	observations := session.inputs[1].Observations
	if len(observations) != 2 || observations[0].SourceRef != missed.ID {
		t.Fatalf("own reply jumped over unread input: %+v", observations)
	}
}

func TestRestartResumesKnownRunWithoutSubmittingAgain(t *testing.T) {
	s, f := setupService(t)
	f.gate = make(chan struct{})
	st, err := s.Create(CreateInput{Name: "Team", Bots: []BotInput{{Name: "A", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	cid := groupOf(st)
	var botID string
	for id := range st.Bots {
		botID = id
	}
	_, runs, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: "once"}}, []string{botID})
	if err != nil {
		t.Fatal(err)
	}
	before := awaitRun(t, s, st.Team.ID, runs[0], "running")
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(context.Background(), s.store, f)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	close(f.gate)
	after := awaitRun(t, restarted, st.Team.ID, runs[0], "completed")
	if *before.Runs[runs[0]].Ref != *after.Runs[runs[0]].Ref {
		t.Fatal("restart replaced the execution reference")
	}
	f.mu.Lock()
	session := f.sessions[after.Runs[runs[0]].Ref.Session.Handle]
	f.mu.Unlock()
	session.mu.Lock()
	defer session.mu.Unlock()
	if len(session.inputs) != 1 {
		t.Fatal("restart resubmitted the original input")
	}
}

func TestAcceptedQueuedInputIsCancelledInEngineWithoutAdvancingCoverage(t *testing.T) {
	s, f := setupService(t)
	f.gate = make(chan struct{})
	f.pending = true
	st, err := s.Create(CreateInput{Name: "Team", Bots: []BotInput{{Name: "A", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	cid := groupOf(st)
	var botID string
	for id := range st.Bots {
		botID = id
	}
	message, runs, err := s.Post(st.Team.ID, cid, []domain.Block{{Type: "text", Text: "queued task"}}, []string{botID})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var admitted domain.State
	for time.Now().Before(deadline) {
		admitted, _, err = s.Read(st.Team.ID)
		if err != nil {
			t.Fatal(err)
		}
		r := admitted.Runs[runs[0]]
		if r.Ref != nil && r.Status == "queued" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	r := admitted.Runs[runs[0]]
	if r.Ref == nil {
		t.Fatal("input was not admitted")
	}
	if err = s.Reset(st.Team.ID, cid, botID); enginebridge.Code(err) != "busy" {
		t.Fatalf("reset discarded an already admitted queued input: %v", err)
	}
	if b := admitted.Bindings[r.BindingID]; b.Covers(message.Seq) {
		t.Fatal("accepted input advanced coverage before being applied")
	}
	if err = s.Cancel(st.Team.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	cancelled := awaitRun(t, s, st.Team.ID, r.ID, "cancelled")
	if cancelled.Bindings[r.BindingID].Covers(message.Seq) {
		t.Fatal("cancelled queued observation was marked applied")
	}
	f.mu.Lock()
	session := f.sessions[r.Ref.Session.Handle]
	f.mu.Unlock()
	session.mu.Lock()
	calls := session.cancelCalls
	session.mu.Unlock()
	if calls == 0 {
		t.Fatal("upper queue status hid the already admitted engine input from cancellation")
	}
	close(f.gate)
	retry, err := s.Retry(st.Team.ID, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	awaitRun(t, s, st.Team.ID, retry, "completed")
	session.mu.Lock()
	defer session.mu.Unlock()
	if len(session.inputs) != 2 || len(session.inputs[1].Observations) != 1 || session.inputs[1].Observations[0].SourceRef != message.ID {
		t.Fatal("unapplied observation was skipped on a new request")
	}
}

func contextIdentity(value enginebridge.SessionContext) string {
	const prefix = "Assigned identity and instructions (current; supersedes earlier versions):\n"
	if _, after, found := strings.Cut(value.Text, prefix); found {
		return strings.SplitN(after, "\n\n", 2)[0]
	}
	return value.Text
}
