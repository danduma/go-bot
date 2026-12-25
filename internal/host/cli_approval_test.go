package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/approvals"
	"kami/internal/authorization"
	"kami/internal/board"
	"kami/internal/cliagents/tasks"
	"kami/internal/connectors"
	"kami/internal/credentials"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

// todoist is the only service that the test's connection reaches.
type todoist struct {
	mu      sync.Mutex
	changes []string
}

func (s *todoist) RoundTrip(r *http.Request) (*http.Response, error) {
	body := `{"results":[]}`
	if r.URL.Path == "/api/v1/user" {
		body = `{"email":"me@example.com"}`
	}
	if r.Method != http.MethodGet {
		s.mu.Lock()
		s.changes = append(s.changes, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func (s *todoist) made() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.changes)
}

// heldTurn is a recorded Codex with one turn, which lasts until finish is called.
func heldTurn(t *testing.T, method, answer string) (tape string, finish func()) {
	t.Helper()
	folder := t.TempDir()
	tape, gate := filepath.Join(folder, "codex.jsonl"), filepath.Join(folder, "gate")
	text := fmt.Sprintf(`{"in":{"id":1,"jsonrpc":"2.0","method":"initialize","params":"$_"}}
{"out":{"id":1,"result":{}}}
{"in":{"jsonrpc":"2.0","method":"initialized"}}
{"in":{"id":2,"jsonrpc":"2.0","method":"thread/%s","params":{"...":true}}}
{"out":{"id":2,"result":{"thread":{"id":"fixture"}}}}
{"in":{"id":3,"jsonrpc":"2.0","method":"turn/start","params":{"clientUserMessageId":"$m","...":true}}}
{"out":{"id":3,"result":{"turn":{"id":"turn-%[1]s"}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"turn-%[1]s"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-%[1]s","item":{"type":"userMessage","id":"user","clientId":"$m"}}}}
{"until":%[2]q}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-%[1]s","item":{"type":"agentMessage","id":"answer","text":%[3]q}}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-%[1]s","status":"completed"}}}}
`, method, gate, answer)
	if err := os.WriteFile(tape, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return tape, func() {
		if err := os.WriteFile(gate, nil, 0600); err != nil {
			t.Error(err)
		}
	}
}

func deleteItem(number int) map[string]string {
	return map[string]string{"connection": "todoist", "method": "DELETE", "url": fmt.Sprintf("https://api.todoist.com/api/v1/tasks/%d", number), "reason": fmt.Sprintf("Delete item %d", number)}
}

// dutyDesk is a Host with a topic, and a connection that allows changes without asking.
type dutyDesk struct {
	*backgroundFixture
	root     string
	desk     *approvalDesk
	web      *todoist
	accounts *connectors.Service
	folder   *memory.Folder
	duties   *topics.Duties
	topics   *topics.Service
}

func newDutyDesk(t *testing.T, endpoint string) *dutyDesk {
	t.Helper()
	root := t.TempDir()
	f := newBackgroundFixture(t, root, uuid.NewString(), endpoint)
	pages, err := board.Open(filepath.Join(root, "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	desk, err := openApprovals(filepath.Join(root, "approvals.sqlite"), f.native, pages)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := credentials.Open(filepath.Join(root, "credentials.yaml"), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keys.Close() })
	web := &todoist{}
	accounts, err := connectors.Open(t.Context(), connectors.Options{Path: filepath.Join(root, "connectors.sqlite"), Credentials: keys, Authorization: authorization.New(keys), Transport: web, Approvals: desk.Service})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = accounts.Close() })
	if err := desk.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = desk.Close(context.Background()) })
	write := connectors.Write
	if _, err := accounts.Add(t.Context(), connectors.Input{Service: "todoist", Values: map[string]string{"token": "synthetic"}, Access: &write}); err != nil {
		t.Fatal(err)
	}

	folder := memory.NewFolder(filepath.Join(root, "memory"))
	service := topics.New(folder, filepath.Join(root, ".dsh", "storages", "topics.json"), topicChats{native: f.native, root: root, claim: (&sessionformat.ProcessClaims{}).Acquire})
	if err := service.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.native.Schedule.SetSessionTargetCheck(f.native.ValidateScheduleDestination)
	duties, err := topics.NewDuties(service, f.native.Schedule, filepath.Join(root, ".dsh", "storages", "duties.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return &dutyDesk{backgroundFixture: f, root: root, desk: desk, web: web, accounts: accounts, folder: folder, topics: service, duties: duties}
}

// set makes or changes a duty of the topic.
func (d *dutyDesk) set(t *testing.T, title string, askFirst bool) topics.Duty {
	t.Helper()
	duty, err := d.duties.Set(t.Context(), "work", topics.DutyChange{Title: title, When: topics.OnSchedule, Instructions: "Tidy the list.", AskFirst: &askFirst, Schedule: "DTSTART:20990105T090000Z\nRRULE:FREQ=WEEKLY"})
	if err != nil {
		t.Fatal(err)
	}
	return duty
}

// waiting is the newest of the changes that wait, once there are this many.
func (d *dutyDesk) waiting(t *testing.T, count int) approvals.Request {
	t.Helper()
	var list []approvals.Request
	eventually(t, fmt.Sprint(count, " changes wait"), func() bool {
		var err error
		if list, err = d.desk.Waiting(); err != nil {
			t.Fatal(err)
		}
		return len(list) == count
	})
	if count == 0 {
		return approvals.Request{}
	}
	return list[count-1]
}

// A duty asks first, and the connection allows changes without asking. The agent that the
// duty's turn gives the work to has to ask as well, also after a restart and when somebody
// else tells it to go on, and so does the chat when it acts on the agent's news.
func TestADutysAgentAsksFirst(t *testing.T) {
	endpoint := scriptedModel(t, func(number int, body string) []any {
		switch number {
		case 1:
			return backgroundCall("subagent", map[string]any{"description": "Tidy the list", "job": "Operations", "prompt": "Delete item 1."})
		case 3: // The agent's result woke the chat.
			if !strings.Contains(body, "I asked for item 1.") {
				t.Error("the chat was woken by something else")
			}
			return backgroundCall("connected_api", deleteItem(2))
		}
		return backgroundText("Noted.")
	})
	d := newDutyDesk(t, endpoint)
	f, root, desk, web, accounts, folder, duties := d.backgroundFixture, d.root, d.desk, d.web, d.accounts, d.folder, d.duties
	duty := d.set(t, "Tidy up", true)

	approval := taskApprovals{duties: duties, folder: folder, requests: desk.Get, tasks: new(atomic.Pointer[tasks.Service])}
	source := &cliToolSource{root: root, presets: newHostPresetRegistry(), connectors: accounts, approvals: approval}
	hooks := taskHooks{Deliver: deliverTaskNews(f.native, nil), Opened: approval.tasks.Store}
	tape, finish := heldTurn(t, "start", "I asked for item 1.")
	host := openRecordedTasks(t, f.native, root, tape, hooks)
	chat, build := uuid.NewString(), f.native.Build
	f.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err != nil {
			return nil, err
		}
		turn := func(ctx context.Context) tasks.Approval { return approval.ofCall(ctx, runtime) }
		runtime.Factory.LocalToolSource = func(ctx context.Context, _ string) ([]agent.Tool, error) {
			scope := func() connectors.Scope {
				scope := connectors.Scope{All: true, Workspace: runtime.Identity.Workspace, Origin: approvals.Origin{Chat: id}}
				approval.hold(&scope, turn(ctx))
				return scope
			}
			desk := taskDesk{host: func() *hostCLIAgents { return host }, chat: id, workspace: runtime.Identity.Workspace, approval: turn}
			return append(heldTools(nil, accounts, scope), desk.tools(standardPresetDefinition().Tools)...), nil
		}
		return runtime, nil
	}
	if _, err := f.native.Activate(t.Context(), chat, false); err != nil {
		t.Fatal(err)
	}
	// change is what the agent's own call of Kami's tool does.
	change := func(id string, number int) {
		t.Helper()
		eventually(t, "the agent works", func() bool {
			list, err := host.Tasks.List(t.Context(), "")
			return err == nil && len(list) == 1 && list[0].State == "running"
		})
		session, err := host.Engine.ToolSessionFor(t.Context(), enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: id})
		if err != nil {
			t.Fatal(err)
		}
		tools, err := (&cliToolCatalog{engine: host.Engine, source: source.tools}).resolve(t.Context(), session.Token)
		if err != nil {
			t.Fatal(err)
		}
		arguments, _ := json.Marshal(deleteItem(number))
		if out, err := cliSourceTestTool(t, tools.Tools, "connected_api").Execute(t.Context(), arguments); err != nil || out != approvals.WaitText {
			t.Fatalf("item %d: %q %v; changed: %v", number, out, err, web.made())
		}
	}

	if _, err := f.native.DeliverSchedule(t.Context(), chat, "[SCHEDULE REMINDER]\nThis is\nschedule_id_json: \""+duty.ScheduleID+"\"\n"); err != nil {
		t.Fatal(err)
	}
	var id string
	eventually(t, "the duty gives the work away", func() bool {
		list, err := host.Tasks.List(t.Context(), chat)
		if err != nil || len(list) != 1 {
			return false
		}
		id = list[0].Task.ID
		return list[0].State == "running"
	})
	change(id, 1)
	first := d.waiting(t, 1)
	if first.Chat != chat || first.Task != id || first.Duty != duty.Path || len(web.made()) != 0 {
		t.Fatalf("%+v; changed: %v", first, web.made())
	}
	// The news has to come after the duty's own turn, and starts one that has no reminder.
	eventually(t, "the duty's turn is over", func() bool {
		runtime, ok := f.native.Session(chat)
		return ok && runtime.OpenTurn() == 0 && strings.Contains(chatSaid(t, f.native, chat), "Noted.")
	})
	finish()
	if second := d.waiting(t, 2); second.Chat != chat || second.Duty != duty.Path || !strings.Contains(second.Detail, "tasks/2") || len(web.made()) != 0 {
		t.Fatalf("what the chat did with the result: %+v; changed: %v", second, web.made())
	}

	// The Host starts again, the duty is removed, and a turn without a duty sends more work.
	if err := host.Engine.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	approval.tasks.Store(nil)
	if err := duties.Remove(t.Context(), "work", duty.Slug); err != nil {
		t.Fatal(err)
	}
	tape, finish = heldTurn(t, "resume", "I asked for item 3.")
	host = openRecordedTasks(t, f.native, root, tape, hooks)
	owner := taskDesk{host: func() *hostCLIAgents { return host }, chat: chat}
	if _, err := owner.Send(t.Context(), id, "Item 3 too.", ""); err != nil {
		t.Fatal(err)
	}
	change(id, 3)
	third := d.waiting(t, 3)
	if third.Task != id || third.Duty != duty.Path || len(web.made()) != 0 {
		t.Fatalf("%+v; changed: %v", third, web.made())
	}
	finish()

	// The owner presses on two devices, and each change is made once.
	for _, r := range []approvals.Request{first, third} {
		var pressing sync.WaitGroup
		for range 2 {
			pressing.Go(func() {
				if _, err := desk.Answer(r.ID, r.Hash, true); err != nil {
					t.Error(err)
				}
			})
		}
		pressing.Wait()
	}
	eventually(t, "the chat hears of both changes", func() bool { return strings.Count(chatSaid(t, f.native, chat), "Kami made it") == 2 })
	made := web.made()
	slices.Sort(made)
	if !slices.Equal(made, []string{"DELETE /api/v1/tasks/1", "DELETE /api/v1/tasks/3"}) {
		t.Fatalf("changed: %v", made)
	}
}

// The outcome of what a duty's turn asked for starts a turn without a reminder. What the
// chat does then is still the duty's work, however often that repeats. The owner's own
// messages have nothing to do with it.
func TestADutyAsksAgainAfterAnOutcome(t *testing.T) {
	d := newDutyDesk(t, scriptedModel(t, func(number int, _ string) []any {
		if number%2 == 1 { // Every turn makes one change and ends.
			return backgroundCall("connected_api", deleteItem((number+1)/2))
		}
		return backgroundText("Noted.")
	}))
	report, duty := d.set(t, "Report", false), d.set(t, "Tidy up", true)
	approval := taskApprovals{duties: d.duties, folder: d.folder, requests: d.desk.Get}
	chat, build := uuid.NewString(), d.native.Build
	d.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err != nil {
			return nil, err
		}
		runtime.Factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
			return heldTools(nil, d.accounts, func() connectors.Scope {
				scope := connectors.Scope{All: true, Workspace: runtime.Identity.Workspace, Origin: approvals.Origin{Chat: id, Task: turnTask(runtime.OpenTurn())}}
				approval.hold(&scope, approval.ofTurn(runtime.OpenTurnEvents()))
				return scope
			}), nil
		}
		return runtime, nil
	}
	runtime, err := d.native.Activate(t.Context(), chat, false)
	if err != nil {
		t.Fatal(err)
	}
	turns := 0
	over := func() {
		t.Helper()
		turns++
		eventually(t, fmt.Sprint("turn ", turns, " is over"), func() bool {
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
			return ended == turns
		})
	}
	remind := func() {
		t.Helper()
		items, _ := json.Marshal([]map[string]string{{"schedule_id": report.ScheduleID}, {"schedule_id": duty.ScheduleID}})
		if _, err := d.native.DeliverSchedule(t.Context(), chat, "[SCHEDULE REMINDER BATCH]\nThis is\nreminders_json: "+string(items)+"\n"); err != nil {
			t.Fatal(err)
		}
		over()
	}
	held := func(number int) approvals.Request {
		t.Helper()
		r := d.waiting(t, 1)
		if r.Chat != chat || r.Duty != duty.Path || !strings.Contains(r.Detail, fmt.Sprint("tasks/", number)) {
			t.Fatalf("item %d: %+v", number, r)
		}
		return r
	}
	answer := func(r approvals.Request, allow bool) {
		t.Helper()
		if _, err := d.desk.Answer(r.ID, r.Hash, allow); err != nil {
			t.Fatal(err)
		}
		over()
	}
	made := func(want ...int) {
		t.Helper()
		var paths []string
		for _, number := range want {
			paths = append(paths, fmt.Sprint("DELETE /api/v1/tasks/", number))
		}
		if got := d.web.made(); !slices.Equal(got, paths) {
			t.Fatalf("changed: %v, want %v", got, paths)
		}
	}

	remind()
	answer(held(1), true)
	made(1)
	answer(held(2), false)
	third := held(3)
	made(1)

	// The owner no longer wants to be asked, so the next outcome does not make it ask.
	d.set(t, "Tidy up", false)
	answer(third, true)
	made(1, 3, 4)

	// It asks again, and is removed while a change waits. What it asked for still counts.
	d.set(t, "Tidy up", true)
	remind()
	fifth := held(5)
	if err := d.duties.Remove(t.Context(), "work", duty.Slug); err != nil {
		t.Fatal(err)
	}
	answer(fifth, false)
	held(6)
	if _, err := runtime.SubmitText(t.Context(), "Delete item 7."); err != nil {
		t.Fatal(err)
	}
	over()
	held(6)
	made(1, 3, 4, 7)
}
