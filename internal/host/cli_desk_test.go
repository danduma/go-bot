package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/memory"
	"kami/harness/tools"
	"kami/internal/cliagents"
	"kami/internal/cliagents/tasks"
	"kami/internal/hostruntime"
	"kami/internal/inputattachments"
	"kami/internal/proactive"
	"kami/internal/testsupport/clifixture"
)

// codexTurns is a recorded Codex that answers each message with one of the texts.
func codexTurns(t *testing.T, answers ...string) string {
	t.Helper()
	open, err := os.ReadFile(filepath.Join("..", "engineadapters", "cliagent", "testdata", "open.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var tape strings.Builder
	tape.Write(open)
	for i, answer := range answers {
		text, _ := json.Marshal(answer)
		fmt.Fprintf(&tape, `{"in":{"id":%[1]d,"jsonrpc":"2.0","method":"turn/start","params":{"clientUserMessageId":"$m%[2]d","...":true}}}
{"out":{"id":%[1]d,"result":{"turn":{"id":"turn-%[2]d"}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"turn-%[2]d"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-%[2]d","item":{"type":"userMessage","id":"user-%[2]d","clientId":"$m%[2]d"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-%[2]d","item":{"type":"agentMessage","id":"answer-%[2]d","text":%[3]s}}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-%[2]d","status":"completed"}}}}
`, i+3, i+1, text)
	}
	path := filepath.Join(t.TempDir(), "codex.jsonl")
	if err := os.WriteFile(path, []byte(tape.String()), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// openRecordedTasks runs the real engine, driver and task service on a recorded Codex.
func openRecordedTasks(t *testing.T, native *hostruntime.NativeHost, root, tape string, hooks taskHooks) *hostCLIAgents {
	t.Helper()
	folders, backend := cliagents.Folders{Root: root}, recordedCodex{t, tape}
	options := taskChat(native, inputattachments.Store{})
	options.Root, options.Backend = folders.Session(""), backend
	engine, service, err := openTasks(t.Context(), options, tasks.Options{Folders: folders, Programs: clifixture.Unconfined{}, Home: func(bool) []string { return nil }, Pick: backend.Pick}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close(context.Background()) })
	return &hostCLIAgents{Engine: engine, Tasks: service}
}

// scriptedModel answers each request with what the script makes of it.
func scriptedModel(t *testing.T, script func(number int, body string) []any) string {
	t.Helper()
	var mu sync.Mutex
	number := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		number++
		answer := script(number, string(body))
		mu.Unlock()
		backgroundResponse(w, answer)
	}))
	t.Cleanup(func() { server.CloseClientConnections(); server.Close() })
	return server.URL
}

func toolResults(t *testing.T, native *hostruntime.NativeHost, chat string) string {
	t.Helper()
	runtime, ok := native.Session(chat)
	if !ok {
		t.Fatal("the chat is gone")
	}
	events, err := runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, event := range events {
		if event.Type == "tool/result" {
			out.Write(event.Data)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// The whole way from a chat: Kami starts a task, hears the result, sends more work to the
// same agent, hears that result too, and reads the task.
func TestChatDelegatesFollowsUpAndReads(t *testing.T) {
	var host *hostCLIAgents
	task := func() string {
		list, err := host.Tasks.List(t.Context(), "")
		if err != nil || len(list) != 1 {
			t.Errorf("tasks: %+v %v", list, err)
			return ""
		}
		return list[0].Task.ID
	}
	endpoint := scriptedModel(t, func(number int, body string) []any {
		switch number {
		case 1:
			for _, name := range []string{"subagent", "send_message", "read_agent", "agents_status", "agent_account", "agent_cli", "list_agents", "interrupt_agent"} {
				if !strings.Contains(body, `"name":"`+name+`"`) {
					t.Errorf("the model was not offered %s", name)
				}
			}
			return backgroundCall("subagent", map[string]any{"description": "Make the page", "job": "Frontend engineer", "prompt": "Make a page.", "include_conversation": true})
		case 2:
			return backgroundText("I started it.")
		case 3: // The first result woke the chat.
			return backgroundCall("send_message", map[string]string{"agent_id": task(), "message": "Now make it blue."})
		case 4:
			return backgroundText("I asked for blue.")
		case 5:
			return backgroundCall("read_agent", map[string]string{"agent_id": task()})
		}
		return backgroundText("It is blue now.")
	})
	root := t.TempDir()
	native := newBackgroundFixture(t, root, uuid.NewString(), endpoint, false).native
	host = openRecordedTasks(t, native, root, codexTurns(t, "The page is made.", "The page is blue."), taskHooks{Deliver: deliverTaskNews(native, nil)})
	chat, build := uuid.NewString(), native.Build
	native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err != nil {
			return nil, err
		}
		desk := taskDesk{host: func() *hostCLIAgents { return host }, chat: id, workspace: runtime.Identity.Workspace, conversation: runtime.DurableSessionEvents}
		runtime.Factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
			return desk.tools(standardPresetDefinition().Tools), nil
		}
		return runtime, nil
	}
	runtime, err := native.Activate(t.Context(), chat, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.SubmitText(t.Context(), "Have somebody make the page for Anna."); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the chat has both results and answers", func() bool { return strings.Contains(chatSaid(t, native, chat), "It is blue now.") })
	said, results := chatSaid(t, native, chat), toolResults(t, native, chat)
	for _, wanted := range []string{"The page is made.", "The page is blue."} {
		if strings.Count(said, wanted) != 1 {
			t.Errorf("the chat did not hear %q once:\n%s", wanted, said)
		}
	}
	if strings.Contains(results, `"isError":true`) || !strings.Contains(results, "The page is blue.") || !strings.Contains(results, "recorded") {
		t.Errorf("tool results:\n%s", results)
	}
	// The agent got the conversation as a file.
	files, err := filepath.Glob(filepath.Join((cliagents.Folders{Root: root}).Session(task()), "files", "*"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if text, err := os.ReadFile(files[0]); err != nil || !strings.Contains(string(text), "make the page for Anna") {
		t.Fatalf("conversation: %q %v", text, err)
	}

	// Another chat can neither see nor direct the task, and deleting this one ends it.
	other := taskDesk{host: func() *hostCLIAgents { return host }, chat: uuid.NewString()}
	if rows, err := other.List(t.Context()); err != nil || len(rows.([]taskRow)) != 0 {
		t.Fatal(rows, err)
	}
	if _, err := other.Send(t.Context(), task(), "Stop.", ""); err == nil {
		t.Fatal("another chat sent a message to the task")
	}
	if err := host.chatDeleted(chat); err != nil {
		t.Fatal(err)
	}
	if list, err := host.Tasks.List(t.Context(), ""); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

// The owner stops Kami's turn right after it gave the work away.
func TestTaskOutlivesTheTurnThatStartedIt(t *testing.T) {
	native, chat := parentChat(t)
	root := t.TempDir()
	host := openRecordedTasks(t, native, root, codexTurns(t, "Done all the same."), taskHooks{Deliver: deliverTaskNews(native, nil)})
	desk := taskDesk{host: func() *hostCLIAgents { return host }, chat: chat, workspace: t.TempDir()}
	turn, stop := context.WithCancel(t.Context())
	_, err := desk.Start(turn, tools.AgentTask{Description: "Sort files", Job: "Operations", Prompt: "Sort them."})
	stop()
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the chat hears the result", func() bool { return strings.Contains(chatSaid(t, native, chat), "Done all the same.") })
}

// A task of the background Agent wakes it, not a chat of the owner.
func TestBackgroundAgentHearsOfItsTask(t *testing.T) {
	heard := make(chan string, 16)
	endpoint := scriptedModel(t, func(_ int, body string) []any {
		if strings.Contains(body, "The prices fell.") {
			heard <- body
		}
		return backgroundText("Noted.")
	})
	root, main := t.TempDir(), uuid.NewString()
	f := newBackgroundFixture(t, root, main, endpoint)
	background := func() *backgroundService { return f.b }
	host := openRecordedTasks(t, f.native, root, codexTurns(t, "The prices fell."), taskHooks{Deliver: deliverTaskNews(f.native, background)})
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool { return f.b.service.Snapshot().CompletedTurn == 1 })
	duty := f.b.service.Snapshot().SessionID
	desk := taskDesk{host: func() *hostCLIAgents { return host }, chat: duty, workspace: t.TempDir()}
	if _, err := desk.Start(t.Context(), tools.AgentTask{Description: "Watch prices", Job: "Researcher", Prompt: "Look at the prices."}); err != nil {
		t.Fatal(err)
	}
	waitBackground(t, func() bool { return len(heard) > 0 })
	waitBackground(t, func() bool { s := f.b.service.Snapshot(); return s.CompletedTurn == 2 && len(s.News) == 0 })
	if said := chatSaid(t, f.native, main); strings.Contains(said, "The prices fell.") {
		t.Fatalf("the result went to the main chat:\n%s", said)
	}
}

func TestBackgroundAgentMayDelegate(t *testing.T) {
	names := func(selection agentpreset.Selection) (names []string) {
		for _, tool := range (taskDesk{}).tools(selection) {
			names = append(names, tool.Spec().Name)
		}
		return names
	}
	if got := names(proactive.PresetDefinition().Tools); !slices.Equal(got, []string{"subagent", "send_message", "interrupt_agent", "list_agents", "read_agent"}) {
		t.Fatal(got)
	}
	if got := names(standardPresetDefinition().Tools); len(got) != 8 {
		t.Fatal(got)
	}
	if standardPresetDefinition().Tools.Allows("subagent_fork", "builtin:subagent_fork") {
		t.Fatal("include_conversation replaces subagent_fork")
	}
}

func TestTopicNotesReachItsTasks(t *testing.T) {
	folder := memory.NewFolder(filepath.Join(t.TempDir(), "memory"))
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	for _, n := range []memory.Note{{Place: "topics/travel", Title: "Trains", Body: "Prefers night trains.", Type: "Note"}, {Place: "topics/work", Title: "Office", Body: "Never on Fridays.", Type: "Note"}} {
		if _, _, err := folder.Save(t.Context(), n, memory.Source{By: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	text, err := topicNotes(folder)(t.Context(), tasks.Task{Place: tasks.Place{Topic: "travel"}})
	if err != nil || !strings.Contains(text, "Prefers night trains.") || strings.Contains(text, "Fridays") {
		t.Fatalf("%q %v", text, err)
	}
	if text, err := topicNotes(folder)(t.Context(), tasks.Task{}); err != nil || text != "" {
		t.Fatalf("%q %v", text, err)
	}
}

func TestAgentAccountToolChangesAccounts(t *testing.T) {
	settings, _ := hostTestAccount(t)
	h, err := openHostCLIAgents(t.Context(), t.TempDir(), clifixture.Unconfined{}, func(bool) []string { return nil }, settings, func(string, any) {}, taskChat(nil, inputattachments.Store{}), taskHooks{})
	if err != nil || h == nil {
		t.Fatal(h, err)
	}
	t.Cleanup(func() { _ = h.Close(context.Background()) })
	first, second := cliagents.NewAccount(cliagents.Codex, "Work", cliagents.SignedIn), cliagents.NewAccount(cliagents.Claude, "Home", cliagents.SignedIn)
	store := h.Manager.Accounts.Installs.Store
	if _, err := store.Update(func(s *cliagents.State) error { s.Accounts = []cliagents.Account{first, second}; return nil }); err != nil {
		t.Fatal(err)
	}
	desk := taskDesk{host: func() *hostCLIAgents { return h }, chat: "chat"}
	var tool agent.Tool
	for _, candidate := range desk.tools(agentpreset.Selection{}) {
		if candidate.Spec().Name == "agent_account" {
			tool = candidate
		}
	}
	for _, arguments := range []string{
		`{"action":"rename","account":"Work","name":"Office"}`, `{"action":"note","account":"Office","note":"for big changes"}`,
		`{"action":"disable","account":"` + first.ID + `"}`, `{"action":"reorder","order":["Home"]}`,
	} {
		if _, err := tool.Execute(t.Context(), json.RawMessage(arguments)); err != nil {
			t.Fatal(arguments, err)
		}
	}
	state, err := store.Read()
	if err != nil || state.Accounts[0].ID != second.ID || state.Accounts[1].Name != "Office" || state.Accounts[1].Note != "for big changes" || state.Accounts[1].Enabled {
		t.Fatalf("%+v %v", state.Accounts, err)
	}
	status, err := desk.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := json.Marshal(status); !strings.Contains(string(data), `"name":"Office"`) {
		t.Fatalf("%s", data)
	}
	if err := h.Manager.Accounts.Remove(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	if state, err := store.Read(); err != nil || len(state.Accounts) != 1 {
		t.Fatalf("%+v %v", state.Accounts, err)
	}
}
