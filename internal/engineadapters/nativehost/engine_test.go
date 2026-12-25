package nativehost

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/attachments"
	sessionformat "kami/harness/session"
	"kami/harness/skills"
	"kami/harness/tools"
	"kami/internal/agentfs"
	"kami/internal/executor"
	"kami/internal/hostruntime"
	"kami/internal/modeldata"
	"kami/internal/sessionmeta"
)

func textInput(text string) enginebridge.Input {
	return enginebridge.Input{Observations: []enginebridge.Observation{{SourceRef: "message", Author: enginebridge.Author{Kind: "user", Label: "User"}, Content: []enginebridge.ContentBlock{{Type: "text", Text: text}}}}}
}

func TestMessageInputPreservesMentionsWithoutTaskDirectives(t *testing.T) {
	e := testEngine(t, t.TempDir(), &recordingModel{})
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "channel"})
	if err != nil {
		t.Fatal(err)
	}
	in := enginebridge.Input{Observations: []enginebridge.Observation{{SourceRef: "public-message", Author: enginebridge.Author{Kind: "user", Label: "User"}, Mentions: []enginebridge.Author{{Kind: "bot", ID: "stable-bot-id", Label: "Reviewer"}}, Content: []enginebridge.ContentBlock{{Type: "text", Text: "@Reviewer look at this proposal."}}}}}
	raw, err := s.(*session).encodeInput(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	var message struct {
		Role   string `json:"role"`
		Source struct {
			Kind string `json:"kind"`
		} `json:"source"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err = json.Unmarshal(raw, &message); err != nil {
		t.Fatal(err)
	}
	if message.Role != "user" || message.Source.Kind != "user" || len(message.Content) != 1 {
		t.Fatalf("wrong native message: %s", raw)
	}
	text := message.Content[0].Text
	for _, want := range []string{"@Reviewer look at this proposal.", `"id":"stable-bot-id"`, `"label":"Reviewer"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("message lost original text or mention metadata: %s", text)
		}
	}
	for _, unwanted := range []string{"Current task:", "Respond to observations", "not additional tasks"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("adapter imposed a response directive: %s", text)
		}
	}
	wire, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), `"task"`) {
		t.Fatal("input still has a task field", string(wire))
	}
}

type testBuilder struct{ workspace string }

func (b testBuilder) BuildNative(context.Context, assembly.NativeRuntimeIdentity, string) (assembly.Resources, error) {
	return assembly.Resources{Files: agentfs.ContainerView{DefaultWorkdir: b.workspace}, Shell: testShell{}, Skills: &skills.Registry{}, Close: func() error { return nil }}, nil
}

type testShell struct{}

func (testShell) Run(context.Context, string, string, int) (tools.ShellResult, error) {
	return tools.ShellResult{}, errors.New("unexpected shell execution")
}

type recordingModel struct {
	mu    sync.Mutex
	calls [][]agent.Message
}

func (m *recordingModel) Complete(_ context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, append([]agent.Message{}, messages...))
	return modeldata.AssistantMessage{Content: "native final reply"}, nil
}
func testEngine(t testing.TB, root string, model agent.Model) *Engine {
	t.Helper()
	host := &hostruntime.NativeHost{UserID: "test"}
	metadata := &sessionmeta.Store{Root: sessionmeta.Directory(root)}
	claims := &sessionformat.ProcessClaims{}
	host.Build = func(id string, _ bool) (*hostruntime.NativeRuntime, error) {
		workspace := filepath.Join(root, "workspaces", id)
		store := sessionformat.FileStore{Root: filepath.Join(root, ".dsh", "sessions"), ProjectCWD: workspace, Claim: claims.Acquire}
		return &hostruntime.NativeRuntime{Identity: assembly.NativeRuntimeIdentity{UserID: "test", SessionID: id, Workspace: workspace}, Factory: assembly.NativeFactory{Storage: executor.NativeFileStorage{Store: store, SessionID: id}, Builder: testBuilder{workspace}, ContextSource: func(ctx context.Context, id string) ([]agent.RuntimeContextSection, error) {
			record, err := metadata.Read(id)
			text := record.Context.Text
			if err != nil || text == "" {
				return nil, err
			}
			return []agent.RuntimeContextSection{{Name: "session-context", Text: text, Source: "builtin:session-context"}}, nil
		}, Model: model, Provider: "test", ModelID: "test", SystemPrompt: "Help the user.", Limits: agent.Limits{MaxSteps: 3, MaxToolCalls: 3}}}, nil
	}
	t.Cleanup(func() { _ = host.Close(context.Background()) })
	return &Engine{ID: "native", Host: host, Metadata: metadata, Files: attachments.FileStore{Root: filepath.Join(root, ".dsh")}}
}

type streamingProbe struct{ started, release chan struct{} }

func (*streamingProbe) Complete(context.Context, []agent.Message, []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	panic("streaming model bypassed")
}
func (m *streamingProbe) StreamChunks(ctx context.Context, _ []agent.Message, _ []agent.ToolSpec, sink agent.ModelStreamSink) (modeldata.AssistantMessage, error) {
	if err := sink(agent.ModelStreamChunk{"type": "block-start", "index": 0, "blockType": "text"}); err != nil {
		return modeldata.AssistantMessage{}, err
	}
	close(m.started)
	select {
	case <-ctx.Done():
		return modeldata.AssistantMessage{}, ctx.Err()
	case <-m.release:
	}
	for _, chunk := range []agent.ModelStreamChunk{{"type": "text-delta", "index": 0, "text": "live reply"}, {"type": "block-end", "index": 0, "block": agent.ModelStreamChunk{"type": "text", "text": "live reply"}}, {"type": "finish", "reason": agent.ModelStreamChunk{"kind": "stop"}}} {
		if err := sink(chunk); err != nil {
			return modeldata.AssistantMessage{}, err
		}
	}
	return modeldata.AssistantMessage{Content: "live reply", OutputBlocks: []modeldata.AssistantOutputBlock{{Type: "text", Text: "live reply"}}}, nil
}
func TestLiveSubscriptionUsesAttemptIdentityForChunkFrames(t *testing.T) {
	model := &streamingProbe{started: make(chan struct{}), release: make(chan struct{})}
	e := testEngine(t, t.TempDir(), model)
	ctx := context.Background()
	s, err := e.Create(ctx, enginebridge.SessionOptions{Scope: "channel"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := s.Submit(ctx, textInput("stream"))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-model.started:
	case <-time.After(5 * time.Second):
		t.Fatal("model did not start")
	}
	sub, err := s.Subscribe(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	close(model.release)
	select {
	case event, ok := <-sub.Events:
		if !ok || event.Type != "text.delta" || event.Text != "live reply" {
			t.Fatalf("missing live chunk: %+v", event)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("chunk without a Turn field was dropped")
	}
	awaitNative(t, s, ref)
}
func awaitNative(t *testing.T, s enginebridge.Session, ref enginebridge.RunRef) enginebridge.FinalOutput {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state, err := s.Inspect(context.Background(), ref)
		if err != nil {
			t.Fatal(err)
		}
		if state.Execution == "completed" {
			out, err := s.Result(context.Background(), ref)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		if state.Terminal() {
			t.Fatalf("unexpected terminal state: %+v", state)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("native execution did not finish")
	return enginebridge.FinalOutput{}
}
func TestDirectNativeCallsResumeOriginalHistoryAndDoNotDeduplicate(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	model := &recordingModel{}
	e := testEngine(t, root, model)
	s, err := e.Create(ctx, enginebridge.SessionOptions{Scope: "channel", Context: enginebridge.SessionContext{Text: "User chosen reviewer"}})
	if err != nil {
		t.Fatal(err)
	}
	input := enginebridge.Input{Observations: []enginebridge.Observation{{SourceRef: "m1", Author: enginebridge.Author{Kind: "user", Label: "User"}, Content: []enginebridge.ContentBlock{{Type: "text", Text: "remember alpha"}}}}}
	first, err := s.Submit(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	out := awaitNative(t, s, first)
	if len(out.Content) != 1 || out.Content[0].Text != "native final reply" {
		t.Fatal(out)
	}
	second, err := s.Submit(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	awaitNative(t, s, second)
	if first.Handle == second.Handle {
		t.Fatal("Host input was deduplicated")
	}
	ref := s.Ref()
	if err = e.Host.Close(ctx); err != nil {
		t.Fatal(err)
	}
	restarted := testEngine(t, root, model)
	resumed, err := restarted.Resume(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	third, err := resumed.Submit(ctx, textInput("continue beta"))
	if err != nil {
		t.Fatal(err)
	}
	awaitNative(t, resumed, third)
	model.mu.Lock()
	defer model.mu.Unlock()
	last := model.calls[len(model.calls)-1]
	alpha, assistant := 0, 0
	for _, m := range last {
		if strings.Contains(m.Content, "remember alpha") {
			alpha++
		}
		if m.Role == "assistant" && strings.Contains(m.Content, "native final reply") {
			assistant++
		}
	}
	if alpha < 2 || assistant < 2 {
		t.Fatalf("engine history was rebuilt or lost: alpha=%d assistant=%d", alpha, assistant)
	}
	meta, err := restarted.Metadata.Read(resumed.(*session).nativeID())
	if err != nil || meta.OwnerScope != "channel" || meta.Context.Text != "User chosen reviewer" {
		t.Fatalf("missing ownership or identity: %+v %v", meta, err)
	}
}

func TestStandingIdentityIsContextNotRepeatedUserInput(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	model := &recordingModel{}
	e := testEngine(t, root, model)
	s, err := e.Create(ctx, enginebridge.SessionOptions{Scope: "channel", Context: enginebridge.SessionContext{Text: "IDENTITY_FIRST\n\nRead the application collaboration skill"}})
	if err != nil {
		t.Fatal(err)
	}
	submit := func(s enginebridge.Session, text string) {
		t.Helper()
		r, err := s.Submit(ctx, textInput(text))
		if err != nil {
			t.Fatal(err)
		}
		awaitNative(t, s, r)
	}
	// The journal keeps every snapshot, but a request carries only the newest.
	assertContext := func(durable ...string) {
		t.Helper()
		want := durable[len(durable)-1]
		model.mu.Lock()
		defer model.mu.Unlock()
		contexts, latest := 0, ""
		for _, message := range model.calls[len(model.calls)-1] {
			for _, stale := range durable[:len(durable)-1] {
				if strings.Contains(message.Content, stale) {
					t.Fatalf("request still contains stale identity %s: %q", stale, message.Content)
				}
			}
			if strings.HasPrefix(message.Content, "Current runtime context.") {
				contexts++
				latest = message.Content
			} else if message.Role == "user" && strings.Contains(message.Content, "IDENTITY_") {
				t.Fatal("identity was included in an ordinary user task", message.Content)
			}
		}
		events, err := s.(*session).runtime.DurableSessionEvents()
		if err != nil {
			t.Fatal(err)
		}
		var durableContexts []string
		for _, event := range events {
			var message struct {
				Source struct {
					Kind string `json:"kind"`
				} `json:"source"`
			}
			if json.Unmarshal(event.Data, &message) == nil && message.Source.Kind == "runtime-context" {
				durableContexts = append(durableContexts, string(event.Data))
			}
		}
		if len(durableContexts) != len(durable) {
			t.Fatalf("startup instructions were not durable runtime-context: %d", len(durableContexts))
		}
		for i, identity := range durable {
			if !strings.Contains(durableContexts[i], identity) {
				t.Fatalf("durable context %d lost %s: %s", i, identity, durableContexts[i])
			}
		}
		if contexts != 1 || !strings.Contains(latest, want) || !strings.Contains(latest, "Read the application collaboration skill") {
			t.Fatalf("wrong standing context: count=%d latest=%q", contexts, latest)
		}
	}
	submit(s, "first ordinary request")
	submit(s, "second ordinary request")
	assertContext("IDENTITY_FIRST")
	if err = s.UpdateContext(ctx, enginebridge.SessionContext{Text: "IDENTITY_SECOND\n\nRead the application collaboration skill"}); err != nil {
		t.Fatal(err)
	}
	submit(s, "third ordinary request")
	assertContext("IDENTITY_FIRST", "IDENTITY_SECOND")
	ref := s.Ref()
	if err = e.Host.Close(ctx); err != nil {
		t.Fatal(err)
	}
	restarted := testEngine(t, root, model)
	s, err = restarted.ResumeConfigured(ctx, ref, enginebridge.SessionContext{Text: "IDENTITY_SECOND\n\nRead the application collaboration skill"})
	if err != nil {
		t.Fatal(err)
	}
	submit(s, "continue after restart")
	assertContext("IDENTITY_FIRST", "IDENTITY_SECOND")
	model.mu.Lock()
	defer model.mu.Unlock()
	found := false
	for _, message := range model.calls[len(model.calls)-1] {
		found = found || strings.Contains(message.Content, "first ordinary request")
	}
	if !found {
		t.Fatal("updating startup identity discarded execution history")
	}
}

func TestSessionEnvironmentIsDurableAndIndependentFromInstructions(t *testing.T) {
	root := t.TempDir()
	e := testEngine(t, root, &recordingModel{})
	session, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "channel", Context: enginebridge.SessionContext{Text: "First"}, Environment: map[string]string{"KAMI_ID": "member-id"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.UpdateContext(t.Context(), enginebridge.SessionContext{Text: "Renamed identity"}); err != nil {
		t.Fatal(err)
	}
	ref := session.Ref()
	id, _ := NativeSessionID(ref)
	record, err := e.Metadata.Read(id)
	if err != nil || record.Environment["KAMI_ID"] != "member-id" || len(record.Environment) != 1 {
		t.Fatal(record, err)
	}
	if err := e.Host.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	restarted := testEngine(t, root, &recordingModel{})
	if _, err := restarted.ResumeConfigured(t.Context(), ref, enginebridge.SessionContext{Text: "Latest"}); err != nil {
		t.Fatal(err)
	}
	environment := restarted.Metadata.Environment(id)
	if len(environment) != 1 || environment[0] != "KAMI_ID=member-id" {
		t.Fatal(environment)
	}
}

type markerModel struct{}

func (markerModel) Complete(context.Context, []agent.Message, []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	return modeldata.AssistantMessage{Content: "[[react:🚆]]\nWhich one?\n```replies\nTrain\nPlane\n```"}, nil
}

func TestResultGivesOtherServicesPlainText(t *testing.T) {
	s, err := testEngine(t, t.TempDir(), markerModel{}).Create(t.Context(), enginebridge.SessionOptions{Scope: "channel"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := s.Submit(t.Context(), textInput("Plan my trip"))
	if err != nil {
		t.Fatal(err)
	}
	if out := awaitNative(t, s, ref); len(out.Content) != 1 || out.Content[0].Text != "Which one?\n\n- Train\n- Plane" {
		t.Fatalf("result = %+v", out)
	}
}
