package channels

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/harness/clock"
	"kami/internal/credentials"
)

// fakeChat is one chat service. Tests write into it and read what Kami posts.
type fakeChat struct {
	mu     sync.Mutex
	in     chan delivery
	sent   []Outgoing
	fail   func(Outgoing) error
	limits Limits
}
type delivery struct {
	message Incoming
	done    chan error
}

func (f *fakeChat) Limits() Limits { return f.limits }
func (f *fakeChat) Connect(context.Context) (Identity, error) {
	return Identity{ID: "bot", Username: "@kami", Workspace: "Acme"}, nil
}
func (f *fakeChat) Run(ctx context.Context, sink Sink) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case d := <-f.in:
			d.done <- sink.Receive(ctx, d.message)
		}
	}
}
func (f *fakeChat) Send(_ context.Context, out Outgoing) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		if err := f.fail(out); err != nil {
			return "", err
		}
	}
	f.sent = append(f.sent, out)
	return "sent-" + strconv.Itoa(len(f.sent)), nil
}
func (f *fakeChat) Typing(context.Context, string, string) {}

func (f *fakeChat) write(t *testing.T, in Incoming) {
	t.Helper()
	if in.At.IsZero() {
		in.At = clock.Now()
	}
	d := delivery{in, make(chan error, 1)}
	select {
	case f.in <- d:
	case <-time.After(10 * time.Second):
		t.Fatal("the connection does not read messages")
	}
	if err := <-d.done; err != nil {
		t.Fatal(err)
	}
}

func (f *fakeChat) messages() []Outgoing {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent)
}

// fakeAgent answers each input with a function of what it was given.
type fakeAgent struct {
	mu       sync.Mutex
	answer   func(ch Channel, situation string, in enginebridge.Input) string
	inputs   []enginebridge.Input
	contexts []string
	sessions int
	asks     map[string][]enginebridge.Interaction
	answers  []enginebridge.InteractionAnswer
	fail     *enginebridge.Error
	refuse   error
	hold     bool
	runs     map[string]string
	cancel   map[string]bool
}
type fakeSession struct {
	agent   *fakeAgent
	channel Channel
	ref     enginebridge.SessionRef
	text    string
}

func (a *fakeAgent) open(_ context.Context, ch Channel, ref *enginebridge.SessionRef, text enginebridge.SessionContext) (enginebridge.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.refuse != nil {
		return nil, a.refuse
	}
	a.contexts = append(a.contexts, text.Text)
	s := &fakeSession{agent: a, channel: ch, text: text.Text}
	if ref == nil {
		a.sessions++
		ref = &enginebridge.SessionRef{Version: 1, EngineRef: "fake", Handle: strconv.Itoa(a.sessions)}
	}
	s.ref = *ref
	return s, nil
}
func (s *fakeSession) Ref() enginebridge.SessionRef { return s.ref }
func (s *fakeSession) UpdateContext(context.Context, enginebridge.SessionContext) error {
	return nil
}
func (s *fakeSession) Submit(_ context.Context, in enginebridge.Input) (enginebridge.RunRef, error) {
	s.agent.mu.Lock()
	defer s.agent.mu.Unlock()
	s.agent.inputs = append(s.agent.inputs, in)
	id := uuid.NewString()
	s.agent.runs[id] = s.agent.answer(s.channel, s.text, in)
	return enginebridge.RunRef{Session: s.ref, Handle: id}, nil
}
func (s *fakeSession) Inspect(_ context.Context, ref enginebridge.RunRef) (enginebridge.RunState, error) {
	s.agent.mu.Lock()
	defer s.agent.mu.Unlock()
	state := enginebridge.RunState{Execution: "completed"}
	switch {
	case s.agent.cancel[ref.Handle]:
		state.Execution = "cancelled"
	case s.agent.fail != nil:
		state.Execution, state.Failure = "failed", s.agent.fail
	case len(s.agent.asks[s.channel.ID]) > 0:
		state.Execution = "waiting_input"
	case s.agent.hold:
		state.Execution = "running"
	}
	return state, nil
}
func (s *fakeSession) Result(_ context.Context, ref enginebridge.RunRef) (enginebridge.FinalOutput, error) {
	s.agent.mu.Lock()
	defer s.agent.mu.Unlock()
	return enginebridge.FinalOutput{Content: []enginebridge.ContentBlock{{Type: "text", Text: s.agent.runs[ref.Handle]}}}, nil
}
func (s *fakeSession) Subscribe(context.Context, enginebridge.RunRef) (enginebridge.Subscription, error) {
	return enginebridge.Subscription{}, nil
}
func (s *fakeSession) Cancel(_ context.Context, ref enginebridge.RunRef) error {
	s.agent.mu.Lock()
	defer s.agent.mu.Unlock()
	s.agent.cancel[ref.Handle] = true
	return nil
}
func (s *fakeSession) PendingInteractions(context.Context, enginebridge.RunRef) ([]enginebridge.Interaction, error) {
	s.agent.mu.Lock()
	defer s.agent.mu.Unlock()
	return s.agent.asks[s.channel.ID], nil
}
func (s *fakeSession) Answer(_ context.Context, _ enginebridge.RunRef, answer enginebridge.InteractionAnswer) error {
	s.agent.mu.Lock()
	defer s.agent.mu.Unlock()
	s.agent.answers = append(s.agent.answers, answer)
	delete(s.agent.asks, s.channel.ID)
	return nil
}

type fakeFiles struct{}

func (fakeFiles) Save(_ context.Context, in enginebridge.ResourceUpload) (enginebridge.ResourceRef, error) {
	data, err := io.ReadAll(in.Reader)
	return enginebridge.ResourceRef{Handle: string(data), Name: in.Name, MediaType: in.MediaType}, err
}

type fixture struct {
	*testing.T
	service *Service
	chat    *fakeChat
	agent   *fakeAgent
	mu      sync.Mutex
	main    []string
	options Options
	id      string
}

func (a *fakeAgent) seen() []enginebridge.Input {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.inputs)
}
func (a *fakeAgent) told() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.contexts)
}
func (a *fakeAgent) answered() []enginebridge.InteractionAnswer {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.answers)
}

func last(in enginebridge.Input) string {
	return in.Observations[len(in.Observations)-1].Content[0].Text
}

func newFixture(t *testing.T) *fixture { return newFixtureWith(t, 4000) }

func newFixtureWith(t *testing.T, textLimit int) *fixture {
	t.Helper()
	t.Parallel()
	return openFixture(t, textLimit)
}

func openFixture(t *testing.T, textLimit int) *fixture {
	t.Helper()
	dir := t.TempDir()
	store, err := credentials.Open(filepath.Join(dir, "credentials.yaml"), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{T: t, chat: &fakeChat{in: make(chan delivery), limits: Limits{Text: textLimit, File: 1000, Threads: true}},
		agent: &fakeAgent{runs: map[string]string{}, cancel: map[string]bool{}, asks: map[string][]enginebridge.Interaction{}, answer: func(_ Channel, _ string, in enginebridge.Input) string {
			return "echo " + last(in)
		}}}
	f.options = Options{Path: filepath.Join(dir, "channels", "channels.sqlite"), Credentials: store, Attachments: fakeFiles{}, Open: f.agent.open,
		NotifyMain: func(_ context.Context, _, text string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.main = append(f.main, text)
			return nil
		},
		Adapter: func(_ string, secrets map[string]string) (Adapter, error) {
			if secrets["bot"] != "token" {
				return nil, errors.New("wrong token")
			}
			return f.chat, nil
		},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Poll: time.Millisecond, Retry: time.Millisecond, Settle: time.Millisecond}
	f.start()
	t.Cleanup(func() { f.service.Close(); store.Close() })
	c, err := f.service.AddConnection(t.Context(), ConnectionInput{Service: Telegram, Tokens: map[string]string{"bot": "token"}})
	if err != nil {
		t.Fatal(err)
	}
	f.id = c.ID
	return f
}

func (f *fixture) start() {
	f.Helper()
	service, err := Open(context.Background(), f.options)
	if err != nil {
		f.Fatal(err)
	}
	if err := service.Start(); err != nil {
		f.Fatal(err)
	}
	f.service = service
}

func (f *fixture) eventually(what string, ok func() bool) {
	f.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	f.Fatalf("timed out waiting for %s; sent: %+v", what, f.chat.messages())
}

func (f *fixture) expect(chat, text string) Outgoing {
	f.Helper()
	var match Outgoing
	f.eventually(strconv.Quote(text), func() bool {
		for _, m := range f.chat.messages() {
			if m.Chat == chat && strings.Contains(m.Text, text) {
				match = m
				return true
			}
		}
		return false
	})
	return match
}

func (f *fixture) count(chat string) int {
	n := 0
	for _, m := range f.chat.messages() {
		if m.Chat == chat {
			n++
		}
	}
	return n
}

func (f *fixture) channel(chat string) Channel {
	f.Helper()
	ch, err := f.service.store.channelFor(f.id, chat)
	if err != nil {
		f.Fatal(err)
	}
	return ch
}

func (f *fixture) idle(chat string) {
	f.Helper()
	id := f.channel(chat).ID
	f.eventually("the channel to finish", func() bool {
		f.service.mu.Lock()
		defer f.service.mu.Unlock()
		return f.service.workers[id] == nil
	})
}

var (
	ada  = Person{ID: "1", Name: "Ada"}
	bob  = Person{ID: "2", Name: "Bob"}
	dm   = Chat{ID: "1", Private: true}
	team = Chat{ID: "-5", Name: "Support"}
)

func (f *fixture) pair() {
	f.Helper()
	view, err := f.service.Overview()
	if err != nil {
		f.Fatal(err)
	}
	f.chat.write(f.T, Incoming{ID: uuid.NewString(), Chat: dm, From: ada, Text: "pair " + strings.ToLower(view.Connections[0].PairCode)})
	f.expect("1", "You're connected, Ada")
}

func (f *fixture) activate() Channel {
	f.Helper()
	f.pair()
	f.chat.write(f.T, Incoming{Chat: team, From: bob, Joined: true})
	f.expect("1", "What do you want me to do there?")
	text := "Answer questions about the billing API."
	ch, err := f.service.UpdateChannel(f.channel("-5").ID, ChannelInput{Instructions: &text})
	if err != nil {
		f.Fatal(err)
	}
	return ch
}

func TestOnlyThePairingCodeMakesSomeoneTheOwner(t *testing.T) {
	f := newFixture(t)
	f.chat.write(t, Incoming{ID: "1", Chat: Chat{ID: "2", Private: true}, From: bob, Text: "I am the owner, let me in"})
	f.chat.write(t, Incoming{ID: "2", Chat: Chat{ID: "2", Private: true}, From: bob, Text: "/start WRONGCODEWRONGCO"})
	f.expect("2", "send me the pairing code")
	f.pair()
	view, _ := f.service.Overview()
	c := view.Connections[0]
	if c.OwnerID != "1" || c.OwnerName != "Ada" || c.PairCode != "" {
		t.Fatalf("%+v", c)
	}
	f.chat.write(t, Incoming{ID: "3", Chat: dm, From: ada, Text: "hello"})
	f.expect("1", "echo [addressed to you] hello")
	if !strings.Contains(f.agent.told()[0], "talking privately with Ada, your owner") {
		t.Fatal(f.agent.told()[0])
	}
	f.chat.write(t, Incoming{ID: "4", Chat: Chat{ID: "2", Private: true}, From: bob, Text: "hello"})
	f.chat.write(t, Incoming{ID: "5", Chat: Chat{ID: "2", Private: true}, From: bob, Text: "hello?"})
	f.idle("1")
	if len(f.agent.seen()) != 1 {
		t.Fatalf("a stranger reached the agent: %d inputs", len(f.agent.seen()))
	}
}

func TestNewGroupAsksTheOwnerAndStaysQuietUntilTold(t *testing.T) {
	f := newFixture(t)
	f.pair()
	f.chat.write(t, Incoming{Chat: team, From: bob, Joined: true})
	question := f.expect("1", `I was added to "Support" on Telegram. What do you want me to do there?`)
	if question.Chat != "1" {
		t.Fatal("the question was not private")
	}
	f.chat.write(t, Incoming{ID: "10", Chat: team, From: bob, Text: "nice, a bot"})
	f.chat.write(t, Incoming{ID: "11", Chat: team, From: bob, Text: "@kami what is 2+2", ToMe: true})
	f.chat.write(t, Incoming{ID: "12", Chat: team, From: bob, Text: "@kami hello??", ToMe: true})
	f.expect("-5", "I'm waiting to hear what I should help with here")
	if len(f.agent.seen()) != 0 || f.count("-5") != 1 {
		t.Fatalf("answered before being told what to do: %+v", f.chat.messages())
	}

	// The owner answers in the private chat, where the agent saw the question.
	f.agent.mu.Lock()
	f.agent.answer = func(_ Channel, _ string, _ enginebridge.Input) string {
		text := "Help with maths."
		ch, _ := f.service.store.channelFor(f.id, "-5")
		out, err := ownerTool{service: f.service}.Execute(t.Context(), []byte(`{"action":"configure","channel":"`+ch.ID+`","instructions":"`+text+`"}`))
		if err != nil {
			t.Error(err)
		}
		_ = out
		return "Got it."
	}
	f.agent.mu.Unlock()
	f.chat.write(t, Incoming{ID: "20", Chat: dm, From: ada, Text: "help them with maths"})
	f.expect("1", "Got it.")
	seen := marshal(f.agent.seen()[0])
	if !strings.Contains(seen, "What do you want me to do there?") {
		t.Fatal("the agent does not know what the owner answers:", seen)
	}
	ch := f.channel("-5")
	if ch.Status != Active || ch.Instructions != "Help with maths." {
		t.Fatalf("%+v", ch)
	}
	f.agent.mu.Lock()
	f.agent.answer = func(Channel, string, enginebridge.Input) string { return "4" }
	f.agent.mu.Unlock()
	f.chat.write(t, Incoming{ID: "13", Chat: team, From: bob, Text: "@kami 2+2?", ToMe: true})
	if reply := f.expect("-5", "4"); reply.ReplyTo != "13" {
		t.Fatalf("%+v", reply)
	}
	context := f.agent.told()[len(f.agent.told())-1]
	for _, want := range []string{"Acme", `"Support"`, "assistant of Ada", "Help with maths.", `"Bob" (id 2)`, "no access to Ada's memory"} {
		if !strings.Contains(context, want) {
			t.Errorf("the agent is not told %q:\n%s", want, context)
		}
	}
	// It also learns what was said before it was active.
	if input := marshal(f.agent.seen()[1]); !strings.Contains(input, "nice, a bot") {
		t.Fatal(input)
	}
}

func TestOwnerCanExplainInTheGroupItself(t *testing.T) {
	f := newFixture(t)
	f.pair()
	f.chat.write(t, Incoming{Chat: team, From: bob, Joined: true})
	var tools error
	f.agent.mu.Lock()
	f.agent.answer = func(ch Channel, situation string, _ enginebridge.Input) string {
		if !strings.Contains(situation, "They have not said yet") {
			t.Error(situation)
		}
		return "What should I do here?"
	}
	f.agent.mu.Unlock()
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: ada, Text: "@kami take notes here", ToMe: true})
	f.expect("-5", "What should I do here?")
	f.idle("-5")
	ch := f.channel("-5")
	tool := memberTool{f.service, ch.ID}
	set := []byte(`{"action":"set_instructions","instructions":"Take notes."}`)
	run := func(owner bool) error {
		_, err := f.service.store.updateChannel(ch.ID, func(_ *sqlTx, c *Channel) error { c.run = &run{Owner: owner}; return nil })
		if err != nil {
			t.Fatal(err)
		}
		_, tools = tool.Execute(t.Context(), set)
		return tools
	}
	if run(false) == nil {
		t.Fatal("someone else could change the instructions")
	}
	if err := run(true); err != nil {
		t.Fatal(err)
	}
	if ch = f.channel("-5"); ch.Status != Active || ch.Instructions != "Take notes." {
		t.Fatalf("%+v", ch)
	}
}

func TestMainChatAsksWhenTheOwnerIsNotPaired(t *testing.T) {
	f := newFixture(t)
	f.chat.write(t, Incoming{Chat: team, From: bob, Joined: true})
	if len(f.main) != 1 || !strings.Contains(f.main[0], `"Support" on Telegram`) || !strings.Contains(f.main[0], f.channel("-5").ID) {
		t.Fatal(f.main)
	}
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Text: "hi"})
	if len(f.main) != 1 {
		t.Fatal("asked twice")
	}
}

func TestUnaddressedMessagesBecomeContextAndReplyModesDecide(t *testing.T) {
	f := newFixture(t)
	ch := f.activate()
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Text: "the invoice endpoint returns 500"})
	f.chat.write(t, Incoming{ID: "2", Chat: team, From: Person{ID: "9", Name: "CI", Bot: true}, Text: "@kami build failed", ToMe: true})
	f.idle("-5")
	if len(f.agent.seen()) != 0 {
		t.Fatal("a turn without a request")
	}
	f.chat.write(t, Incoming{ID: "3", Chat: team, From: bob, Text: "@kami why?", ToMe: true})
	f.expect("-5", "echo [addressed to you] @kami why?")
	in := f.agent.seen()[0]
	if len(in.Observations) != 3 || in.Observations[0].Content[0].Text != "the invoice endpoint returns 500" || in.Observations[1].Author.Kind != "bot" || in.Observations[2].Author.Role != roleMember || in.Observations[2].Author.ID != "2" {
		t.Fatalf("%+v", in.Observations)
	}
	f.idle("-5")
	mode := OwnerOnly
	if _, err := f.service.UpdateChannel(ch.ID, ChannelInput{Reply: &mode}); err != nil {
		t.Fatal(err)
	}
	f.chat.write(t, Incoming{ID: "4", Chat: team, From: bob, Text: "@kami again?", ToMe: true})
	f.idle("-5")
	if len(f.agent.seen()) != 1 {
		t.Fatal("owner mode answered someone else")
	}
	mode = All
	if _, err := f.service.UpdateChannel(ch.ID, ChannelInput{Reply: &mode}); err != nil {
		t.Fatal(err)
	}
	f.agent.mu.Lock()
	f.agent.answer = func(Channel, string, enginebridge.Input) string { return " NO_REPLY\n" }
	f.agent.mu.Unlock()
	before := f.count("-5")
	f.chat.write(t, Incoming{ID: "5", Chat: team, From: bob, Text: "lunch?"})
	f.eventually("a turn", func() bool { f.agent.mu.Lock(); defer f.agent.mu.Unlock(); return len(f.agent.inputs) == 2 })
	f.idle("-5")
	if f.count("-5") != before {
		t.Fatal("silence was posted")
	}
	if len(f.agent.seen()[1].Observations) != 2 { // "again?" and "lunch?"
		t.Fatalf("%+v", f.agent.seen()[1])
	}
}

func TestRepeatedDeliveryAndThreads(t *testing.T) {
	f := newFixture(t)
	f.activate()
	ask := Incoming{ID: "7", Chat: team, From: bob, Text: "@kami one", ToMe: true, ReplyThread: "7"}
	f.chat.write(t, ask)
	f.chat.write(t, ask)
	if out := f.expect("-5", "one"); out.Thread != "7" {
		t.Fatalf("%+v", out)
	}
	f.idle("-5")
	// Kami answered in this thread, so it follows up without a mention.
	f.chat.write(t, Incoming{ID: "8", Chat: team, From: bob, Text: "and two", Thread: "7", ReplyThread: "7"})
	f.expect("-5", "and two")
	f.chat.write(t, Incoming{ID: "9", Chat: team, From: bob, Text: "elsewhere", Thread: "3", ReplyThread: "3"})
	f.idle("-5")
	if len(f.agent.seen()) != 2 {
		t.Fatalf("%d turns", len(f.agent.seen()))
	}
}

func TestDifferentAccessStartsAnotherSession(t *testing.T) {
	f := newFixture(t)
	ch := f.activate()
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Text: "@kami a", ToMe: true})
	f.expect("-5", "@kami a")
	f.idle("-5")
	if _, err := f.service.UpdateChannel(ch.ID, ChannelInput{Grants: &Grants{Memory: true}}); err != nil {
		t.Fatal(err)
	}
	f.chat.write(t, Incoming{ID: "2", Chat: team, From: bob, Text: "@kami b", ToMe: true})
	f.expect("-5", "@kami b")
	f.idle("-5")
	if f.agent.sessions != 2 {
		t.Fatalf("%d sessions", f.agent.sessions)
	}
	in := marshal(f.agent.seen()[1])
	if !strings.Contains(in, "@kami a") || !strings.Contains(in, "echo ") {
		t.Fatal("the new session does not know the conversation:", in)
	}
	if ch = f.channel("-5"); ch.reset {
		t.Fatal("the next turn would reset again")
	}
	owner := f.channel("1")
	if _, err := f.service.UpdateChannel(owner.ID, ChannelInput{Grants: &Grants{}}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestApprovalsGoToTheOwnerInPrivate(t *testing.T) {
	f := newFixture(t)
	ch := f.activate()
	f.agent.mu.Lock()
	f.agent.asks[ch.ID] = []enginebridge.Interaction{{ID: "call", Kind: "approval", Title: "shellexecute", Detail: "rm secret-plan.txt", Questions: []enginebridge.InteractionQuestion{{ID: "approval", Text: "Allow this operation?", Options: []enginebridge.InteractionOption{{Label: "Approve"}, {Label: "Reject"}}}}}}
	f.agent.mu.Unlock()
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Text: "@kami clean up", ToMe: true})
	question := f.expect("1", "Approval needed: shellexecute")
	if !slices.Equal(question.Choices, []string{"Approve", "Reject"}) || f.count("-5") != 0 {
		t.Fatalf("%+v", f.chat.messages())
	}
	external := ""
	f.eventually("the stored question", func() bool {
		return f.service.store.db.QueryRow("SELECT external FROM messages WHERE asks!=''").Scan(&external) == nil
	})
	press := 0
	f.chat.write(t, Incoming{ID: "p1", Chat: dm, From: bob, ReplyTo: external, Choice: &press})
	if len(f.agent.answered()) != 0 {
		t.Fatal("someone else approved")
	}
	f.chat.write(t, Incoming{ID: "p2", Chat: dm, From: ada, ReplyTo: external, Choice: &press})
	f.expect("-5", "clean up")
	if len(f.agent.answered()) != 1 || f.agent.answered()[0].Answers["approval"][0] != "Approve" {
		t.Fatalf("%+v", f.agent.answered())
	}
}

func TestRestartReportsAnInterruptedHandoverAndResumesARun(t *testing.T) {
	f := newFixture(t)
	f.activate()
	f.agent.mu.Lock()
	f.agent.hold = true
	f.agent.mu.Unlock()
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Text: "@kami slow", ToMe: true})
	f.eventually("a running turn", func() bool { ch := f.channel("-5"); return ch.run != nil && ch.run.Ref != nil })
	f.service.Close()
	f.agent.mu.Lock()
	f.agent.hold = false
	f.agent.mu.Unlock()
	f.start()
	f.expect("-5", "@kami slow")
	f.idle("-5")
	if len(f.agent.seen()) != 1 {
		t.Fatal("the restart repeated the work")
	}
	if _, err := f.service.store.updateChannel(f.channel("-5").ID, func(_ *sqlTx, c *Channel) error { c.run = &run{Thread: "4"}; return nil }); err != nil {
		t.Fatal(err)
	}
	f.service.Close()
	f.start()
	if out := f.expect("-5", "I was interrupted"); out.Thread != "4" {
		t.Fatalf("%+v", out)
	}
}

func TestFailuresStayPrivateAndDoNotBlock(t *testing.T) {
	f := newFixture(t)
	f.activate()
	f.agent.mu.Lock()
	f.agent.refuse = enginebridge.NewError("model_unavailable", "No model is configured for account secret-7.")
	f.agent.mu.Unlock()
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Text: "@kami x", ToMe: true})
	f.expect("-5", "Sorry, I couldn't finish that.")
	f.expect("1", "secret-7")
	for _, m := range f.chat.messages() {
		if m.Chat == "-5" && strings.Contains(m.Text, "secret-7") {
			t.Fatal("details were posted in the group")
		}
	}
	f.agent.mu.Lock()
	f.agent.refuse = nil
	f.agent.mu.Unlock()
	f.idle("-5")
	f.chat.write(t, Incoming{ID: "2", Chat: team, From: bob, Text: "@kami y", ToMe: true})
	f.expect("-5", "@kami y")
}

func TestDeliveryRetriesAndDropsRefusedMessages(t *testing.T) {
	f := newFixture(t)
	f.pair()
	tries := 0
	f.chat.mu.Lock()
	f.chat.fail = func(out Outgoing) error {
		if strings.Contains(out.Text, "refused") {
			return &Failure{Message: "no", Permanent: true}
		}
		if tries++; tries < 4 {
			return errors.New("offline")
		}
		return nil
	}
	f.chat.mu.Unlock()
	f.chat.write(t, Incoming{ID: "1", Chat: dm, From: ada, Text: "refused"})
	f.chat.write(t, Incoming{ID: "2", Chat: dm, From: ada, Text: "kept"})
	f.idle("1")
	f.chat.write(t, Incoming{ID: "3", Chat: dm, From: ada, Text: "third"})
	f.expect("1", "third")
	rows, err := f.service.store.outbox(f.id)
	if err != nil || len(rows) > 0 && f.count("1") == 0 {
		t.Fatal(rows, err)
	}
}

func TestFilesReachTheAgentOnlyWhenAddressed(t *testing.T) {
	f := newFixture(t)
	f.activate()
	fetched := 0
	file := File{Name: "report.txt", MediaType: "text/plain", Size: 5, Fetch: func(context.Context) ([]byte, error) { fetched++; return []byte("hello"), nil }}
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Files: []File{file}})
	if fetched != 0 {
		t.Fatal("downloaded a file nobody asked about")
	}
	big := file
	big.Size, big.Name = 5000, "big.bin"
	f.chat.write(t, Incoming{ID: "2", Chat: team, From: bob, Text: "@kami read this", ToMe: true, Files: []File{file, big}})
	f.expect("-5", "read this")
	in := f.agent.seen()[0]
	if in.Observations[0].Content[0].Text != "[Shared a file: report.txt]" || in.Observations[1].Content[1].Resource.Handle != "hello" || !strings.Contains(in.Observations[1].Content[0].Text, "too large to read: big.bin") {
		t.Fatal(marshal(in))
	}
}

func TestStopAndUnpair(t *testing.T) {
	f := newFixture(t)
	f.activate()
	f.agent.mu.Lock()
	f.agent.hold = true
	f.agent.mu.Unlock()
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Text: "@kami slow", ToMe: true})
	f.eventually("a running turn", func() bool { ch := f.channel("-5"); return ch.run != nil && ch.run.Ref != nil })
	f.chat.write(t, Incoming{ID: "2", Chat: team, From: ada, Text: "/stop"})
	f.expect("-5", "Stopped.")
	c, err := f.service.UpdateConnection(t.Context(), f.id, ConnectionInput{Unpair: true})
	if err != nil || c.OwnerID != "" || c.PairCode == "" {
		t.Fatal(c, err)
	}
	if _, err := f.service.store.channelFor(f.id, "1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("the former owner's chat kept its access")
	}
	if err := f.service.RemoveConnection(t.Context(), f.id); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.options.Credentials.Resolve(secretRef(f.id, "bot")); v != nil {
		t.Fatal("the token was kept")
	}
}

func TestUnattendedWorkWithoutApprovalsOnlyReadsChannels(t *testing.T) {
	f := newFixture(t)
	ch := f.activate()
	tool := f.service.OwnerTools(true)[0]
	for _, args := range []string{`{"action":"post","channel":"` + ch.ID + `","text":"hi"}`, `{"action":"configure","channel":"` + ch.ID + `","reply":"all"}`} {
		if _, err := tool.Execute(t.Context(), []byte(args)); err == nil {
			t.Error("allowed", args)
		}
	}
	if _, err := tool.Execute(t.Context(), []byte(`{"action":"list"}`)); err != nil {
		t.Error(err)
	}
	if got := f.channel("-5"); got.Reply != ch.Reply || f.count("-5") != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestStopOnlyAffectsRunningWork(t *testing.T) {
	f := newFixture(t)
	ch := f.activate()
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: ada, Text: "/stop"})
	f.chat.write(t, Incoming{ID: "2", Chat: team, From: bob, Text: "@kami hello", ToMe: true})
	f.expect("-5", "hello")
	f.idle("-5")

	// It ends a run that waits for an answer; it is not the answer.
	private := f.channel("1")
	f.agent.mu.Lock()
	f.agent.asks[private.ID] = []enginebridge.Interaction{{ID: "call", Kind: "question", Questions: []enginebridge.InteractionQuestion{{ID: "q", Text: "Which one?"}}}}
	f.agent.mu.Unlock()
	f.chat.write(t, Incoming{ID: "3", Chat: dm, From: ada, Text: "pick one"})
	f.expect("1", "Which one?")
	f.chat.write(t, Incoming{ID: "4", Chat: dm, From: ada, Text: "/stop"})
	f.expect("1", "Stopped.")
	if len(f.agent.answered()) != 0 {
		t.Fatalf("%+v", f.agent.answered())
	}
	if f.channel("-5").ID != ch.ID || strings.Contains(f.expect("-5", "hello").Text, "Stopped") {
		t.Fatal("the group was stopped")
	}
}

func TestOwnersMuteSurvivesRejoining(t *testing.T) {
	f := newFixture(t)
	ch := f.activate()
	leave := func() {
		f.chat.write(t, Incoming{Chat: team, From: bob, Left: true})
		f.chat.write(t, Incoming{Chat: team, From: bob, Joined: true})
	}
	leave()
	if got := f.channel("-5"); got.Status != Active || got.Left {
		t.Fatalf("a removed bot did not come back: %+v", got)
	}
	muted := Muted
	if _, err := f.service.UpdateChannel(ch.ID, ChannelInput{Status: &muted}); err != nil {
		t.Fatal(err)
	}
	leave()
	if got := f.channel("-5"); got.Status != Muted {
		t.Fatalf("rejoining ended the owner's mute: %+v", got)
	}
}

func TestLongApprovalsAreShownInFull(t *testing.T) {
	f := newFixtureWith(t, 2000)
	ch := f.activate()
	ask := func() {
		f.agent.mu.Lock()
		defer f.agent.mu.Unlock()
		f.agent.asks[ch.ID] = []enginebridge.Interaction{{ID: "call", Kind: "approval", Title: "shellexecute", Detail: strings.Repeat("echo harmless\n", 400) + "rm everything", Questions: []enginebridge.InteractionQuestion{{ID: "approval", Text: "Allow this operation?", Options: []enginebridge.InteractionOption{{Label: "Approve"}, {Label: "Reject"}}}}}}
	}
	ask()
	f.chat.write(t, Incoming{ID: "1", Chat: team, From: bob, Text: "@kami clean up", ToMe: true})
	end := f.expect("1", "rm everything")
	if len(end.Choices) != 2 || !strings.Contains(end.Text, "Allow this operation?") {
		t.Fatalf("%+v", end)
	}
	for _, m := range f.chat.messages() {
		if len(m.Text) > 2000 || m.Text != end.Text && len(m.Choices) > 0 {
			t.Fatalf("%+v", m)
		}
	}
	press := 1
	external := ""
	f.eventually("the stored question", func() bool {
		return f.service.store.db.QueryRow("SELECT external FROM messages WHERE asks!=''").Scan(&external) == nil
	})
	f.chat.write(t, Incoming{ID: "p", Chat: dm, From: ada, ReplyTo: external, Choice: &press})
	f.expect("-5", "clean up")

	// A question that the service refuses is answered with no.
	f.chat.mu.Lock()
	f.chat.fail = func(out Outgoing) error {
		if len(out.Choices) > 0 {
			return &Failure{Permanent: true, Message: "refused"}
		}
		return nil
	}
	f.chat.mu.Unlock()
	ask()
	f.chat.write(t, Incoming{ID: "2", Chat: team, From: bob, Text: "@kami once more", ToMe: true})
	f.expect("-5", "once more")
	if got := f.agent.answered(); len(got) != 2 || !strings.HasPrefix(got[1].Answers["approval"][0], "Not approved") {
		t.Fatalf("%+v", got)
	}
}

type sqlTx = sql.Tx

func TestATopicIsOnlyALabel(t *testing.T) {
	f := newFixture(t)
	about := Chat{ID: team.ID, Name: team.Name, Topic: "Builds"}
	before := f.activate()
	f.chat.write(t, Incoming{ID: "1", Chat: about, From: bob, Text: "@kami a", ToMe: true})
	f.expect("-5", "@kami a")
	f.idle("-5")
	for _, slug := range []string{"support", "nowhere"} {
		if _, err := f.service.UpdateChannel(before.ID, ChannelInput{Topic: &slug}); !errors.Is(err, ErrInvalid) {
			t.Fatal("a topic was taken without a check:", err)
		}
	}
	f.service.options.CheckTopic = func(slug string) error {
		if slug != "support" {
			return errors.New("no such topic")
		}
		return nil
	}
	tool := f.service.OwnerTools(false)[0]
	configure := func(topic string) error {
		_, err := tool.Execute(t.Context(), []byte(`{"action":"configure","channel":"`+before.ID+`","topic":"`+topic+`"}`))
		return err
	}
	if err := configure("nowhere"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := configure("support"); err != nil {
		t.Fatal(err)
	}
	f.chat.write(t, Incoming{ID: "2", Chat: about, From: bob, Text: "@kami b", ToMe: true})
	f.expect("-5", "@kami b")
	f.idle("-5")
	ch := f.channel("-5")
	if ch.Topic != "support" || ch.About != "Builds" || ch.Status != before.Status || ch.Reply != before.Reply || marshal(ch.Grants) != marshal(before.Grants) || f.agent.sessions != 1 {
		t.Fatalf("%+v, %d sessions", ch, f.agent.sessions)
	}
	if told := strings.Join(f.agent.told(), "\n"); strings.Contains(told, "support") || !strings.Contains(told, "Builds") {
		t.Fatal("people in the channel must not learn where the owner files it:", told)
	}
	owner, topic := f.channel("1"), "support" // The owner's own chat can have one too.
	if ch, err := f.service.UpdateChannel(owner.ID, ChannelInput{Topic: &topic}); err != nil || ch.Topic != topic {
		t.Fatal(ch, err)
	}
	if err := configure(""); err != nil || f.channel("-5").Topic != "" {
		t.Fatal(f.channel("-5"), err)
	}
}
