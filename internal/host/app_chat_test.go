package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/harness/tools"
	"kami/internal/apps"
	"kami/internal/cliagents/tasks"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

type appChatFixture struct {
	*testing.T
	root     string
	main     string
	native   *hostruntime.NativeHost
	store    *apps.Store
	topics   *topics.Service
	chats    *appChats
	fixed    topicChats
	mu       sync.Mutex
	requests []string // what the model was sent
}

func newAppChatFixture(t *testing.T) *appChatFixture {
	t.Helper()
	f := &appChatFixture{T: t, root: t.TempDir(), main: uuid.NewString()}
	endpoint := scriptedModel(t, func(_ int, body string) []any {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests = append(f.requests, body)
		return backgroundText("Noted.")
	})
	f.native = newBackgroundFixture(t, f.root, f.main, endpoint).native
	folder := memory.NewFolder(filepath.Join(f.root, "memory"))
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	f.fixed = topicChats{native: f.native, root: f.root, claim: (&sessionformat.ProcessClaims{}).Acquire}
	f.topics = topics.New(folder, filepath.Join(f.root, ".dsh", "storages", "topics.json"), f.fixed)
	if err := f.topics.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	var err error
	if f.store, err = apps.Open(filepath.Join(f.root, "apps", "apps.sqlite"), filepath.Join(f.root, "workspaces", "apps")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.store.Close() })
	placeApps(f.store, f.topics)
	f.chats = openAppChats(t.Context(), f.store, f.native, f.fixed)
	return f
}

func (f *appChatFixture) app(title, topic string) apps.App {
	f.Helper()
	app, err := f.store.CreateIn(f.Context(), title, "other", topic)
	if err != nil {
		f.Fatal(err)
	}
	return app
}

func (f *appChatFixture) asked() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.requests, "\n")
}

func TestAnAppIsMadeWithItsChat(t *testing.T) {
	f := newAppChatFixture(t)
	app := f.app("Budget", "travel")
	header, err := findHostSession(t.Context(), f.root, app.Chat)
	if err != nil || header.CWD != app.ProjectPath {
		t.Fatalf("%+v %v", header, err)
	}
	if topic, err := f.topics.ChatTopic(app.Chat); err != nil || topic != "travel" {
		t.Fatal(topic, err)
	}
	if _, err := f.store.SetTopic(t.Context(), app.ID, "work"); err != nil {
		t.Fatal(err)
	}
	if topic, err := f.topics.ChatTopic(app.Chat); err != nil || topic != "work" {
		t.Fatal("the chat did not follow its App", topic, err)
	}

	// An App from before, or whose chat could not be made then, has one at the next start.
	f.store.MakeChat = nil
	old := f.app("Old", "")
	if _, err := findHostSession(t.Context(), f.root, old.Chat); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	f.chats = openAppChats(t.Context(), f.store, f.native, f.fixed)
	if _, err := findHostSession(t.Context(), f.root, old.Chat); err != nil {
		t.Fatal(err)
	}
}

func TestAnAppsChatFollowsItsAgentsFile(t *testing.T) {
	f := newAppChatFixture(t)
	app := f.app("Budget", "")
	if err := os.WriteFile(filepath.Join(app.ProjectPath, "AGENTS.md"), []byte("Always use violet here."), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime, err := f.native.Activate(t.Context(), app.Chat, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.SubmitText(t.Context(), "Which colour?"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the chat answers", func() bool { return strings.Contains(chatSaid(t, f.native, app.Chat), "Noted.") })
	if !strings.Contains(f.asked(), "Always use violet here.") {
		t.Fatal("the App's AGENTS.md is not in its chat")
	}
	if sections := f.chats.section(t.Context(), app.Chat); len(sections) != 1 || !strings.Contains(sections[0].Text, app.ID) {
		t.Fatalf("%+v", sections)
	}
	if sections := f.chats.section(t.Context(), uuid.NewString()); sections != nil {
		t.Fatalf("%+v", sections)
	}
}

// appTape is a Codex whose first turn takes two requests and waits for a file before it ends.
// A later process resumes the session for the third.
func appTape(t *testing.T) (path string, finish func()) {
	t.Helper()
	data, err := os.ReadFile(codexTurns(t, "Totals and dark mode are live.", "The export is live."))
	if err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(t.TempDir(), "built")
	var tape strings.Builder
	for line := range strings.Lines(string(data)) {
		if strings.Contains(line, `"id":"answer-1"`) {
			fmt.Fprintf(&tape, `{"in":{"id":4,"jsonrpc":"2.0","method":"turn/steer","params":{"clientUserMessageId":"$second","expectedTurnId":"turn-1","...":true}}}
{"out":{"id":4,"result":{"turnId":"turn-1"}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-1","item":{"type":"userMessage","id":"user-second","clientId":"$second"}}}}
{"until":%q}
`, gate)
		}
		if strings.Contains(line, `"clientUserMessageId":"$m2"`) || strings.Contains(line, `"id":4,"result":{"turn"`) {
			line = strings.Replace(line, `"id":4`, `"id":5`, 1)
		}
		tape.WriteString(line)
	}
	path = filepath.Join(t.TempDir(), "app.jsonl")
	if err := os.WriteFile(path, []byte(tape.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, func() {
		if err := os.WriteFile(gate, nil, 0o600); err != nil {
			t.Error(err)
		}
	}
}

// Requests from a topic, the main chat and the chat of another App all go to the one session
// in the App's folder. The first two share a turn and a build. The App's chat has the
// results, and each chat that asked hears once, with a link.
func TestChangesAskedForAnywhereAreMadeInTheAppsChat(t *testing.T) {
	f := newAppChatFixture(t)
	app, notes := f.app("Budget", "travel"), f.app("Notes", "")
	travel, err := f.topics.Get("travel")
	if err != nil {
		t.Fatal(err)
	}
	main := f.main
	tape, finish := appTape(t)
	var contexts []string
	topicOf := func(_ context.Context, task tasks.Task) (string, error) { return "Topic " + task.Place.Topic, nil }
	host := openRecordedTasks(t, f.native, f.root, tape, taskHooks{
		Deliver: f.chats.news(deliverTaskNews(f.native, nil), nil),
		Context: func(ctx context.Context, task tasks.Task) (string, error) {
			text, err := f.chats.notes(topicOf)(ctx, task)
			f.mu.Lock()
			contexts = append(contexts, text)
			f.mu.Unlock()
			return text, err
		}})
	ask := func(chat, title, prompt string) string {
		t.Helper()
		desk := taskDesk{host: func() *hostCLIAgents { return host }, chat: chat, workspace: t.TempDir(), apps: f.chats}
		out, err := desk.Start(t.Context(), tools.AgentTask{Description: title, Job: "Frontend engineer", Prompt: prompt, CWD: app.ProjectPath})
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(out)
		if !strings.Contains(string(data), app.Chat) {
			t.Fatalf("Kami is not told where the work is: %s", data)
		}
		list, err := host.Tasks.List(t.Context(), "")
		if err != nil || len(list) != 1 {
			t.Fatalf("%+v %v", list, err)
		}
		task := list[0].Task
		if task.Parent != app.Chat || task.Workspace != app.ProjectPath || task.Place.Topic != "travel" {
			t.Fatalf("the work is in the wrong place: %+v", task)
		}
		return task.ID
	}
	first := ask(travel.SessionID, "Add totals", "Show totals.")
	if again := ask(main, "Dark mode", "Make it dark."); again != first {
		t.Fatal("the second request got another session")
	}

	// The test does the agent's work: both changes, one build, with the tool agents have.
	source := &cliToolSource{root: f.root, presets: newHostPresetRegistry(), apps: f.store}
	available, _, err := source.tools(t.Context(), cliagent.ToolSession{Session: enginebridge.SessionRef{Handle: first}, Options: enginebridge.SessionOptions{Parent: app.Chat, Workspace: app.ProjectPath}})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.MkdirAll(filepath.Join(app.ProjectPath, "dist"), 0o700),
		os.WriteFile(filepath.Join(app.ProjectPath, "dist", "index.html"), []byte("<h1>Totals, dark</h1>"), 0o600)); err != nil {
		t.Fatal(err)
	}
	published := false
	for _, tool := range available {
		if tool.Spec().Name == "app" {
			_, err := tool.Execute(t.Context(), json.RawMessage(`{"operation":"publish","id":"`+app.ID+`","sourcePath":"dist"}`))
			if err != nil {
				t.Fatal(err)
			}
			published = true
		}
	}
	if !published {
		t.Fatal("the agent has no app tool")
	}
	finish()

	linked := func(chat, text string) int {
		count := 0
		for line := range strings.Lines(chatSaid(t, f.native, chat)) {
			if strings.HasPrefix(line, "user/message") && strings.Contains(line, text) && strings.Contains(line, `"link":{`) && strings.Contains(line, app.Chat) {
				count++
			}
		}
		return count
	}
	const both, third = "Totals and dark mode are live.", "The export is live."
	eventually(t, "both chats have the link", func() bool { return linked(travel.SessionID, both) > 0 && linked(main, both) > 0 })
	if again := ask(notes.Chat, "Export", "Add an export."); again != first {
		t.Fatal("the lasting session was not used again")
	}
	eventually(t, "the other App's chat has the link", func() bool { return linked(notes.Chat, third) > 0 })

	for chat, want := range map[string][2]int{travel.SessionID: {1, 0}, main: {1, 0}, notes.Chat: {0, 1}} {
		if got := [2]int{linked(chat, both), linked(chat, third)}; got != want {
			t.Errorf("chat %s heard %v, want %v", chat, got, want)
		}
	}
	said := chatSaid(t, f.native, app.Chat)
	for _, text := range []string{both, third, "Show totals.", "Make it dark.", "Add an export."} {
		if strings.Count(said, text) != 1 {
			t.Errorf("the App's chat does not have %q once:\n%s", text, said)
		}
	}
	var kept struct{ Builds []json.RawMessage }
	data, err := os.ReadFile(filepath.Join(f.root, "apps", "apps", app.ID, "builds.json"))
	if err != nil || json.Unmarshal(data, &kept) != nil || len(kept.Builds) != 1 {
		t.Fatalf("not one build with both changes: %s %v", data, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if all := strings.Join(contexts, "\n"); !strings.Contains(all, app.ID) || !strings.Contains(all, "AGENTS.md") || !strings.Contains(all, "Topic travel") {
		t.Errorf("the agent was told: %s", all)
	}
}

func TestDeletingAnAppDeletesItsChat(t *testing.T) {
	f := newAppChatFixture(t)
	var archived []string
	f.native.SaveArchive = func(_ context.Context, id string) error { archived = append(archived, id); return nil }
	app := f.app("Budget", "")
	if err := f.store.Delete(t.Context(), app.ID); err != nil {
		t.Fatal(err)
	}
	if len(archived) != 1 || archived[0] != app.Chat {
		t.Fatal(archived)
	}
}

func TestCLIAgentsGetTheAppBuilderSkill(t *testing.T) {
	home, agents := t.TempDir(), t.TempDir()
	skill := filepath.Join(agents, "skills", "app-builder", "SKILL.md")
	if err := seedAppBuilder(home, agents); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(skill); err != nil {
		t.Fatal(err)
	}
	// A deletion by the owner stays.
	if err := os.RemoveAll(filepath.Dir(skill)); err != nil {
		t.Fatal(err)
	}
	if err := seedAppBuilder(home, agents); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(skill); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
