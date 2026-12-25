package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/assembly"
	sessionformat "kami/harness/session"
	"kami/internal/approvals"
	"kami/internal/apps"
	"kami/internal/executor"
	"kami/internal/hostruntime"
	"kami/internal/modeldata"
	"kami/internal/topics"
)

func placedApps(t *testing.T) (string, *topics.Service, *apps.Store) {
	t.Helper()
	root, service := topicFixture(t)
	store, err := apps.Open(filepath.Join(root, "apps", "apps.sqlite"), filepath.Join(root, "workspaces", "apps"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	placeApps(store, service)
	return root, service, store
}

func TestAnAppMadeInATopicBelongsToIt(t *testing.T) {
	_, service, store := placedApps(t)
	travel, err := service.Get("travel")
	if err != nil {
		t.Fatal(err)
	}
	run := func(chat, call string) (apps.App, error) {
		tool := appTool{store: store, origin: func() approvals.Origin { return approvals.Origin{Chat: chat} }}
		raw, err := tool.Execute(t.Context(), json.RawMessage(call))
		var app apps.App
		if err == nil {
			err = json.Unmarshal([]byte(raw), &app)
		}
		return app, err
	}
	budget, err := run(travel.SessionID, `{"operation":"create","title":"Budget"}`)
	if err != nil || budget.Topic != "travel" {
		t.Fatalf("%+v %v", budget, err)
	}
	if other, err := run("main", `{"operation":"create","title":"Notes"}`); err != nil || other.Topic != "" {
		t.Fatalf("%+v %v", other, err)
	}
	if work, err := run(travel.SessionID, `{"operation":"create","title":"Hours","topic":"work"}`); err != nil || work.Topic != "work" {
		t.Fatalf("%+v %v", work, err)
	}
	// A wrong topic makes no app, so trying again makes no second one.
	if _, err := run("main", `{"operation":"create","title":"Lost","topic":"nowhere"}`); err == nil {
		t.Fatal("an unknown topic was accepted")
	}
	if list, _ := store.List(t.Context()); len(list) != 3 {
		t.Fatalf("%d apps", len(list))
	}
	if moved, err := run("main", `{"operation":"update","id":"`+budget.ID+`","topic":""}`); err != nil || moved.Topic != "" {
		t.Fatalf("%+v %v", moved, err)
	}
	if renamed, err := run("main", `{"operation":"update","id":"`+budget.ID+`","title":"Lisbon","topic":"work"}`); err != nil || renamed.Topic != "work" || renamed.Title != "Lisbon" {
		t.Fatalf("%+v %v", renamed, err)
	}
	// An archived topic takes no more apps. The owner's client hears the same as Kami.
	if _, err := service.Archive(t.Context(), "travel", true); err != nil {
		t.Fatal(err)
	}
	if app, err := run(travel.SessionID, `{"operation":"create","title":"Late"}`); err != nil || app.Topic != "" {
		t.Fatalf("%+v %v", app, err)
	}
	w := httptest.NewRecorder()
	store.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPatch, "/v1/apps/"+budget.ID, strings.NewReader(`{"topic":"travel"}`)))
	if w.Code != http.StatusBadRequest {
		t.Fatal(w.Code, w.Body)
	}
}

func TestATaggedAppIsGivenToKamiForSixMessages(t *testing.T) {
	root, service, store := placedApps(t)
	budget, err := store.CreateIn(t.Context(), "Travel budget", "finance", "travel")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteRecords(t.Context(), budget.ID, []apps.RecordMutation{{ChangeID: "one", Operation: "put", Collection: "expenses", ID: "1", Value: json.RawMessage(`{"amount":62}`)}}); err != nil {
		t.Fatal(err)
	}
	store.Create(t.Context(), "Notes", "")
	var runtime *hostruntime.NativeRuntime
	var given []string // What the model was given of the tagged apps, at each call.
	model := appPresetModelFunc(func(_ context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
		last := ""
		for _, message := range messages {
			if strings.Contains(message.Content, "Current runtime context") {
				last = ""
				if _, section, ok := strings.Cut(message.Content, "The owner tagged these Apps"); ok {
					last = section
				}
			}
		}
		given = append(given, last)
		return modeldata.AssistantMessage{Content: "ok"}, nil
	})
	claims := &sessionformat.ProcessClaims{}
	runtime = &hostruntime.NativeRuntime{
		Identity: assembly.NativeRuntimeIdentity{UserID: "owner", SessionID: "00000000-0000-4000-8000-000000000091", Workspace: root},
		Factory: assembly.NativeFactory{Presets: newHostPresetRegistry(), Storage: executor.NativeFileStorage{Store: sessionformat.FileStore{Root: filepath.Join(root, "journals"), ProjectCWD: root, Claim: claims.Acquire}, SessionID: "00000000-0000-4000-8000-000000000091"},
			PresetToolProviders: map[string]assembly.NativePresetToolProvider{"app": newAppToolProvider(store)},
			Builder:             backgroundTestBuilder{root: root}, Model: model, Provider: "test", ModelID: "test", SystemPrompt: assembly.DefaultCoreSystemPrompt, Limits: agent.Limits{MaxSteps: 4, MaxToolCalls: 4, MaxModelCalls: 4},
			ContextSource: func(ctx context.Context, _ string) ([]agent.RuntimeContextSection, error) {
				return taggedApps(ctx, store, runtime), nil
			}},
		PrepareUserMessage: prepareTopicMessage(service, store),
	}
	if err := runtime.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Stop(context.Background()) })
	for n, text := range []string{"Hello", "How much is left in @travel budget?", "2", "3", "4", "5", "6", "7"} {
		if _, err := runtime.SubmitText(t.Context(), text); err != nil {
			t.Fatal(err)
		}
		waitForAnswers(t, runtime, n+1)
	}
	if len(given) != 8 {
		t.Fatalf("%d calls", len(given))
	}
	for n, section := range given {
		want := n >= 1 && n <= 6
		if got := strings.Contains(section, budget.ID) && strings.Contains(section, "expenses"); got != want {
			t.Errorf("message %d: given %t: %s", n, got, section)
		}
		if strings.Contains(section, "Notes") {
			t.Error("an app that was not tagged was given")
		}
	}
}

// A turn asks for its tagged Apps while it holds the Agent. A changed reminder holds the
// runtime then and waits for the Agent, so asking must not wait for the runtime.
func TestATurnFindsItsTaggedAppsWhileAReminderChanges(t *testing.T) {
	root, service, store := placedApps(t)
	budget, err := store.CreateIn(t.Context(), "Travel budget", "finance", "travel")
	if err != nil {
		t.Fatal(err)
	}
	const chat = "00000000-0000-4000-8000-000000000092"
	native := &hostruntime.NativeHost{UserID: "owner"}
	t.Cleanup(func() { _ = native.Close(context.Background()) })
	asking, ask := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var given []agent.RuntimeContextSection
	model := appPresetModelFunc(func(context.Context, []agent.Message, []agent.ToolSpec) (modeldata.AssistantMessage, error) {
		return modeldata.AssistantMessage{Content: "ok"}, nil
	})
	claims := &sessionformat.ProcessClaims{}
	native.Build = func(id string, _ bool) (*hostruntime.NativeRuntime, error) {
		var runtime *hostruntime.NativeRuntime
		runtime = &hostruntime.NativeRuntime{
			Identity: assembly.NativeRuntimeIdentity{UserID: "owner", SessionID: id, Workspace: root},
			Factory: assembly.NativeFactory{Presets: newHostPresetRegistry(), Storage: executor.NativeFileStorage{Store: sessionformat.FileStore{Root: filepath.Join(root, "journals"), ProjectCWD: root, Claim: claims.Acquire}, SessionID: id},
				PresetToolProviders: map[string]assembly.NativePresetToolProvider{"app": newAppToolProvider(store)},
				Builder:             backgroundTestBuilder{root: root}, Model: model, Provider: "test", ModelID: "test", SystemPrompt: assembly.DefaultCoreSystemPrompt, Limits: agent.Limits{MaxSteps: 4, MaxToolCalls: 4, MaxModelCalls: 4},
				ContextSource: func(ctx context.Context, _ string) (sections []agent.RuntimeContextSection, _ error) {
					first := false
					once.Do(func() { first = true })
					if !first {
						return taggedApps(ctx, store, runtime), nil
					}
					close(asking)
					<-ask
					read := make(chan []agent.RuntimeContextSection, 1)
					go func() { read <- taggedApps(ctx, store, runtime) }()
					select {
					case given = <-read:
					case <-time.After(5 * time.Second):
						t.Error("the turn waits for the changed reminder")
					}
					return given, nil
				}},
			PrepareUserMessage: prepareTopicMessage(service, store),
		}
		return runtime, nil
	}
	runtime, err := native.Activate(t.Context(), chat, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.SubmitText(t.Context(), "How much is left in @travel budget?"); err != nil {
		t.Fatal(err)
	}
	<-asking
	changed := make(chan error, 1)
	go func() { changed <- native.NotifyScheduleChange(t.Context(), chat, "the reminder has a new title") }()
	// The change is certain to hold the runtime once nobody else can read through it.
	for deadline := time.Now().Add(5 * time.Second); ; {
		read := make(chan struct{})
		go func() { _, _ = runtime.DurableSessionEvents(); close(read) }()
		select {
		case <-read:
			if time.Now().After(deadline) {
				close(ask)
				t.Fatal("the change never reached the runtime")
			}
			continue
		case <-time.After(200 * time.Millisecond):
		}
		break
	}
	close(ask)
	if err := <-changed; err != nil {
		t.Fatal(err)
	}
	waitForAnswers(t, runtime, 1)
	if len(given) != 1 || !strings.Contains(given[0].Text, budget.ID) {
		t.Fatalf("the message being answered tagged the app: %+v", given)
	}
}

func TestTheLongestTagWins(t *testing.T) {
	_, service, _ := placedApps(t)
	others := []topics.Named{{Name: "Travel budget", ID: "a"}, {Name: "Work", ID: "b"}, {Name: "work", ID: "c"}, {Name: "", ID: "d"}}
	for text, want := range map[string][2][]string{
		"@Travel budget, please":     {{}, {"a"}},
		"@Travel budgeting":          {{"travel"}, nil},
		"@work":                      {{"work"}, {"b", "c"}},
		"me@work.example":            {{}, nil},
		"@Travel and @travel BUDGET": {{"travel"}, {"a"}},
	} {
		slugs, ids, err := service.ResolveTagsWith(text, others)
		if err != nil || !slices.Equal(slugs, want[0]) || !slices.Equal(ids, want[1]) {
			t.Errorf("%s: %q %q %v", text, slugs, ids, err)
		}
	}
}

// waitForAnswers waits until a chat has answered so many messages and is idle.
func waitForAnswers(t *testing.T, runtime *hostruntime.NativeRuntime, want int) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		events, err := runtime.DurableSessionEvents()
		if err != nil {
			t.Fatal(err)
		}
		ended := 0
		for _, event := range events {
			if event.Type == "turn/end" {
				ended++
			}
		}
		if ended >= want {
			return
		}
	}
	t.Fatalf("no answer to message %d", want)
}
