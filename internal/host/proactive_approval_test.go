package host

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/internal/approvals"
	"kami/internal/cliagents/tasks"
	"kami/internal/connectors"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

// newsDesk is a dutyDesk whose background Agent has the tools that it has in the Host. In
// each run it makes the call that is ready, if any, and ends. Chats only say "Noted.", unless they
// have an answer ready.
type newsDesk struct {
	*dutyDesk
	main     string
	approval taskApprovals
	host     *hostCLIAgents
	ready    atomic.Pointer[[]any]
	answer   atomic.Pointer[[]any] // the call that a chat makes next, if any
	runs     uint64
}

func newNewsDesk(t *testing.T) *newsDesk {
	t.Helper()
	n := &newsDesk{}
	n.dutyDesk = newDutyDesk(t, scriptedModel(t, func(_ int, body string) []any {
		if strings.Contains(body, `"background_progress"`) {
			if call := n.ready.Swap(nil); call != nil {
				return *call
			}
		} else if !strings.Contains(body, "Summarize the conversation ABOVE") { // This is a chat itself.
			if call := n.answer.Swap(nil); call != nil {
				return *call
			}
		}
		return backgroundText("Noted.")
	}))
	chats, err := n.native.List(t.Context(), "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, chat := range chats.Sessions {
		if n.native.IsMainSession(chat.ID) {
			n.main = chat.ID
		}
	}
	n.approval = taskApprovals{duties: n.duties, folder: n.folder, requests: n.desk.Get, tasks: new(atomic.Pointer[tasks.Service])}
	n.b.duties, n.b.approvals = n.duties, n.approval
	openChat := n.native.Build
	n.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := openChat(id, resume)
		if err == nil {
			runtime.TurnCommitted, runtime.UserMessageAccepted = nil, nil // Only the test starts runs.
			n.holdChat(runtime, n.approval)
		}
		return runtime, err
	}
	build := n.b.build
	n.b.build = func(id, workspace, preset string) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, workspace, preset)
		if err != nil {
			return nil, err
		}
		runtime.Factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
			held := heldTools(nil, n.accounts, func() connectors.Scope {
				scope := connectors.Scope{All: true, Unattended: true, Workspace: workspace, Origin: n.origin()}
				scope.Origin.Duty = "background"
				n.approval.holdBackground(&scope, n.b.asks())
				return scope
			})
			desk := taskDesk{host: func() *hostCLIAgents { return n.host }, chat: id, workspace: workspace, approval: func(context.Context) tasks.Approval { return n.b.asks() }}
			return append(held, desk.tools(standardPresetDefinition().Tools)...), nil
		}
		return runtime, nil
	}
	return n
}

func (n *newsDesk) origin() approvals.Origin { return approvals.Origin{Chat: n.main} }

func (n *newsDesk) news(t *testing.T, slug, title string, askFirst bool) topics.Duty {
	t.Helper()
	duty, err := n.duties.Set(t.Context(), slug, topics.DutyChange{Title: title, When: topics.OnNews, Instructions: "Tidy the list.", AskFirst: &askFirst})
	if err != nil {
		t.Fatal(err)
	}
	return duty
}

func (n *newsDesk) ended(t *testing.T) {
	t.Helper()
	n.runs++
	eventually(t, fmt.Sprint("background run ", n.runs), func() bool {
		state := n.b.service.Snapshot()
		if state.LastError != "" {
			t.Fatal(state.LastError)
		}
		return state.CompletedTurn >= n.runs && n.b.service.Status().Phase != "running"
	})
}

// run is one background run that makes this call.
func (n *newsDesk) run(t *testing.T, call []any) {
	t.Helper()
	n.ready.Store(&call)
	if n.runs == 0 {
		if err := n.b.service.Configure(true, n.main); err != nil {
			t.Fatal(err)
		}
	} else if !n.b.service.RunNow() {
		t.Fatal("background work is off")
	}
	n.ended(t)
}

func (n *newsDesk) made(t *testing.T, want ...int) {
	t.Helper()
	var paths []string
	for _, number := range want {
		paths = append(paths, fmt.Sprint("DELETE /api/v1/tasks/", number))
	}
	if got := n.web.made(); !slices.Equal(got, paths) {
		t.Fatalf("changed: %v, want %v", got, paths)
	}
}

func (n *newsDesk) chatOf(t *testing.T, duty topics.Duty) string {
	t.Helper()
	chat := n.duties.Chat([]string{duty.Path})
	if chat == "" || chat == n.main {
		t.Fatal("the topic has no chat of its own")
	}
	return chat
}

// The connection allows changes without asking, and a news duty asks first. So what the
// background Agent changes waits in the topic's chat while it has that duty, and only then.
func TestANewsDutyAsksFirst(t *testing.T) {
	n := newNewsDesk(t)
	remove := func(number int) []any { return backgroundCall("connected_api", deleteItem(number)) }
	n.news(t, "travel", "Fares", false)
	n.run(t, remove(1))
	n.made(t, 1)

	duty := n.news(t, "work", "Tidy up", true)
	n.run(t, remove(2))
	r := n.waiting(t, 1)
	if r.Chat != n.chatOf(t, duty) || r.Duty != duty.Path {
		t.Fatalf("%+v", r)
	}
	n.made(t, 1)
	for range 2 {
		if _, err := n.desk.Answer(r.ID, r.Hash, true); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the topic's chat hears of it", func() bool { return strings.Contains(chatSaid(t, n.native, r.Chat), "Kami made it") })
	n.made(t, 1, 2)

	if _, err := n.duties.Pause(t.Context(), "work", duty.Slug, true); err != nil {
		t.Fatal(err)
	}
	n.run(t, remove(3))
	n.made(t, 1, 2, 3)

	if _, err := n.duties.Pause(t.Context(), "work", duty.Slug, false); err != nil {
		t.Fatal(err)
	}
	n.news(t, "travel", "Fares", true) // Which of the two topics it is for, nobody can tell.
	n.run(t, remove(4))
	if r := n.waiting(t, 1); r.Chat != n.main {
		t.Fatalf("%+v", r)
	}
	n.made(t, 1, 2, 3)

	n.news(t, "travel", "Fares", false)
	if err := n.duties.Remove(t.Context(), "work", duty.Slug); err != nil {
		t.Fatal(err)
	}
	n.run(t, remove(5))
	n.made(t, 1, 2, 3, 5)
}

// The agent that the background Agent gives the work to has to ask as well, and so does the
// background Agent when it acts on that agent's news, also after the duty was paused.
func TestANewsDutysAgentAsksFirst(t *testing.T) {
	n := newNewsDesk(t)
	duty := n.news(t, "work", "Tidy up", true)
	source := &cliToolSource{root: n.root, presets: newHostPresetRegistry(), connectors: n.accounts, approvals: n.approval, background: n.b.owns, mainOrigin: n.origin}
	tape, finish := heldTurn(t, "start", "I asked for item 1.")
	n.host = openRecordedTasks(t, n.native, n.root, tape, taskHooks{Deliver: deliverTaskNews(n.native, func() *backgroundService { return n.b }), Opened: n.approval.tasks.Store})

	n.run(t, backgroundCall("subagent", map[string]any{"description": "Tidy the list", "job": "Operations", "prompt": "Delete item 1."}))
	var id string
	eventually(t, "the agent works", func() bool {
		list, err := n.host.Tasks.List(t.Context(), "")
		if err != nil || len(list) != 1 || list[0].State != "running" {
			return false
		}
		id = list[0].Task.ID
		return true
	})
	session, err := n.host.Engine.ToolSessionFor(t.Context(), enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: id})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := (&cliToolCatalog{engine: n.host.Engine, source: source.tools}).resolve(t.Context(), session.Token)
	if err != nil {
		t.Fatal(err)
	}
	arguments, _ := json.Marshal(deleteItem(1))
	if out, err := cliSourceTestTool(t, tools.Tools, "connected_api").Execute(t.Context(), arguments); err != nil || out != approvals.WaitText {
		t.Fatalf("%q %v; changed: %v", out, err, n.web.made())
	}
	first := n.waiting(t, 1)
	if first.Chat != n.chatOf(t, duty) || first.Duty != duty.Path || first.Task != id {
		t.Fatalf("%+v", first)
	}
	n.made(t)

	if _, err := n.duties.Pause(t.Context(), "work", duty.Slug, true); err != nil {
		t.Fatal(err)
	}
	call := backgroundCall("connected_api", deleteItem(2))
	n.ready.Store(&call)
	finish() // Its news starts a run, which no longer has the duty.
	n.ended(t)
	if second := n.waiting(t, 2); second.Chat != first.Chat || second.Duty != duty.Path || !strings.Contains(second.Detail, "tasks/2") {
		t.Fatalf("%+v", second)
	}
	n.made(t)

	// A run that has nothing to do with the duty.
	n.run(t, backgroundCall("connected_api", deleteItem(3)))
	n.made(t, 3)
	if _, err := n.desk.Answer(first.ID, first.Hash, true); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the agent's change is made", func() bool { return len(n.web.made()) == 2 })
	n.made(t, 3, 1)
}

// What the background Agent sends to the main chat can be for the duty, and the chat goes on
// with it. The owner's own messages, and what a run without such a duty sends, have nothing
// to do with it.
func TestANewsDutysMessageToTheMainChatAsksFirst(t *testing.T) {
	n := newNewsDesk(t)
	duty := n.news(t, "work", "Tidy up", true)
	then := func(number int) {
		call := backgroundCall("connected_api", deleteItem(number))
		n.answer.Store(&call)
	}
	tell := func() []any {
		return backgroundCall("send_to_main", map[string]string{"message": "The list has an old item."})
	}

	then(1)
	n.run(t, tell())
	r := n.waiting(t, 1)
	if r.Chat != n.main || r.Duty != duty.Path || !strings.Contains(r.Detail, "tasks/1") {
		t.Fatalf("%+v", r)
	}
	n.made(t)

	runtime, ok := n.native.Session(n.main)
	if !ok {
		t.Fatal("the main chat is not open")
	}
	eventually(t, "the main chat's turn is over", func() bool { return runtime.OpenTurn() == 0 })
	then(2)
	if _, err := runtime.SubmitText(t.Context(), "Delete item 2."); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the owner's own change", func() bool { return len(n.web.made()) == 1 })
	n.made(t, 2)

	n.news(t, "work", "Tidy up", false)
	eventually(t, "the main chat's turn is over", func() bool { return runtime.OpenTurn() == 0 })
	then(3)
	n.run(t, tell())
	eventually(t, "a change that needs no asking", func() bool { return len(n.web.made()) == 2 })
	n.made(t, 2, 3)
	n.waiting(t, 1)
}
