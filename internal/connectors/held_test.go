package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/internal/approvals"
	"kami/internal/mcpclient"
)

// deskFixture is a Todoist connection whose changes are put to the owner.
type deskFixture struct {
	*fixture
	reports chan approvals.Request

	mu      sync.Mutex
	changes []string // Everything but lookups, with its body.
	status  int      // What the service answers to them. Zero cuts the connection.
	body    string
	account string
	tools   []string
	toolErr error
}

func newDesk(t *testing.T) *deskFixture {
	t.Helper()
	d := &deskFixture{fixture: newFixture(t), reports: make(chan approvals.Request, 50), status: 200, body: `{"id":"7"}`, account: "me@example.com"}
	d.callTool = func(_ context.Context, server, tool string, args json.RawMessage) (string, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.tools = append(d.tools, server+" "+tool+" "+string(args))
		return "Created.", d.toolErr
	}
	d.web.set(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if r.Method != "GET" {
			sent, _ := io.ReadAll(r.Body)
			d.changes = append(d.changes, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(sent)))
			w.WriteHeader(d.status)
			_, _ = io.WriteString(w, d.body)
			return
		}
		if r.URL.Path == "/api/v1/user" {
			_, _ = io.WriteString(w, `{"email":"`+d.account+`"}`)
			return
		}
		_, _ = io.WriteString(w, `{"results":[]}`)
	})
	d.restart(t)
	ask := Ask
	if _, err := d.Add(t.Context(), Input{Service: "todoist", Values: map[string]string{"token": "good"}, Access: &ask}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.approvals.Close(context.Background()) })
	return d
}

// restart opens everything again on the same files, as the Host does.
func (d *deskFixture) restart(t *testing.T) {
	t.Helper()
	if d.approvals != nil {
		if err := d.approvals.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	d.approvals, err = approvals.Open(approvals.Options{Path: filepath.Join(d.dir, "approvals.sqlite"), Report: func(_ context.Context, r approvals.Request) error {
		d.reports <- r
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	d.open(t)
	if err := d.approvals.Start(); err != nil {
		t.Fatal(err)
	}
}

func (d *deskFixture) call(t *testing.T, scope Scope, args string) (string, error) {
	t.Helper()
	for _, tool := range d.Tools(scope) {
		if tool.Spec().Name == "connected_api" {
			return tool.Execute(t.Context(), json.RawMessage(args))
		}
	}
	t.Fatal("no tool")
	return "", nil
}

const deleteTask = `{"connection":"todoist","method":"DELETE","url":"https://api.todoist.com/api/v1/tasks/1","reason":"It is done"}`

// ask makes a call that has to wait and returns the only request that waits.
func (d *deskFixture) ask(t *testing.T, scope Scope, args string) approvals.Request {
	t.Helper()
	before := len(d.sent())
	if out, err := d.call(t, scope, args); err != nil || out != approvals.WaitText {
		t.Fatalf("%q %v", out, err)
	}
	if got := d.sent(); len(got) != before {
		t.Fatal("sent before the owner answered", got)
	}
	return d.waiting(t)
}

func (d *deskFixture) waiting(t *testing.T) approvals.Request {
	t.Helper()
	list, err := d.approvals.Waiting()
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	return list[0]
}

func (d *deskFixture) sent() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.changes)
}

func (d *deskFixture) allow(t *testing.T, r approvals.Request) {
	t.Helper()
	if _, err := d.approvals.Answer(r.ID, r.Hash, true); err != nil {
		t.Fatal(err)
	}
}

func (d *deskFixture) reported(t *testing.T, state string) approvals.Request {
	t.Helper()
	select {
	case r := <-d.reports:
		if r.State != state {
			t.Fatalf("want %s: %+v", state, r)
		}
		return r
	case <-time.After(20 * time.Second):
		t.Fatal("no report")
		return approvals.Request{}
	}
}

func mine(chat string) Scope { return Scope{All: true, Origin: approvals.Origin{Chat: chat}} }

func TestWhatCannotBeUndoneWaitsInTheChatThatAsked(t *testing.T) {
	d := newDesk(t)
	for name, origin := range map[string]approvals.Origin{
		"chat": {Chat: "main"}, "worker": {Chat: "travel", Task: "task-1"},
		"job": {Chat: "app", Job: "job-1"}, "duty": {Chat: "main", Duty: "news"},
	} {
		t.Run(name, func(t *testing.T) {
			before := len(d.sent())
			r := d.ask(t, Scope{All: true, Origin: origin, Unattended: name != "chat"}, deleteTask)
			origin.Connection = "todoist"
			if !reflect.DeepEqual(r.Origin, origin) || r.Reason != "It is done" || !strings.Contains(r.Title, "Todoist") || !strings.Contains(r.Title, "me@example.com") || !strings.Contains(r.Detail, "DELETE https://api.todoist.com/api/v1/tasks/1") {
				t.Fatalf("%+v", r)
			}
			// Two devices answer at once.
			var both sync.WaitGroup
			for range 2 {
				both.Go(func() { _, _ = d.approvals.Answer(r.ID, r.Hash, true) })
			}
			both.Wait()
			if out := d.reported(t, approvals.Done); out.Chat != origin.Chat || !strings.Contains(out.Outcome, "HTTP 200") {
				t.Fatalf("%+v", out)
			}
			if got := d.sent()[before:]; !slices.Equal(got, []string{"DELETE /api/v1/tasks/1"}) {
				t.Fatal(got)
			}
		})
	}
	r := d.ask(t, mine("main"), `{"connection":"todoist","method":"POST","url":"https://api.todoist.com/api/v1/something-new"}`)
	before := len(d.sent())
	if _, err := d.approvals.Answer(r.ID, r.Hash, false); err != nil {
		t.Fatal(err)
	}
	d.reported(t, approvals.Refused)
	if len(d.sent()) != before {
		t.Fatal("a refused change was made")
	}
}

func TestWhatCanBeUndoneGoesAhead(t *testing.T) {
	d := newDesk(t)
	label := `{"connection":"todoist","method":"POST","url":"https://api.todoist.com/api/v1/tasks/1","body":{"labels":["home"]}}`
	job := mine("app")
	job.Unattended = true
	for i, scope := range []Scope{mine("main"), job, {All: true, Unattended: true}} {
		if out, err := d.call(t, scope, label); err != nil || !strings.Contains(out, "HTTP 200") || len(d.sent()) != i+1 {
			t.Fatal(out, err, d.sent())
		}
	}
	// Other people may change nothing, not even this, and cannot ask for it.
	shared := mine("group")
	shared.ReadOnly = true
	for _, args := range []string{label, deleteTask} {
		if out, err := d.call(t, shared, args); err == nil {
			t.Error(out)
		}
	}
	write := Write
	if _, err := d.Update(t.Context(), "todoist", Input{Access: &write}); err != nil {
		t.Fatal(err)
	}
	if out, err := d.call(t, mine("main"), deleteTask); err != nil || !strings.Contains(out, "HTTP 200") {
		t.Error("the owner allowed changes without asking", out, err)
	}
	if list, err := d.approvals.Waiting(); err != nil || len(list) != 0 || len(d.sent()) != 4 {
		t.Error(list, err, d.sent())
	}
}

func TestAHeldChangeSurvivesARestartAndKeepsItsFile(t *testing.T) {
	d := newDesk(t)
	workspace := t.TempDir()
	file := filepath.Join(workspace, "note.txt")
	if err := os.WriteFile(file, []byte("as shown"), 0o600); err != nil {
		t.Fatal(err)
	}
	scope := mine("main")
	scope.Workspace = workspace
	r := d.ask(t, scope, `{"connection":"todoist","method":"POST","url":"https://api.todoist.com/api/v1/uploads","body_file":"note.txt","save_as":"answer.json"}`)
	if !strings.Contains(r.Detail, "as shown") {
		t.Error(r.Detail)
	}
	if err := os.WriteFile(file, []byte("something else"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.restart(t)
	d.allow(t, d.waiting(t))
	d.reported(t, approvals.Done)
	if got := d.sent(); !slices.Equal(got, []string{"POST /api/v1/uploads as shown"}) {
		t.Error(got)
	}
	if data, _ := os.ReadFile(filepath.Join(workspace, "answer.json")); string(data) != d.body {
		t.Errorf("saved %q", data)
	}
}

func TestTheOutcomeSaysWhatIsKnown(t *testing.T) {
	d := newDesk(t)
	for status, state := range map[int]string{204: approvals.Done, 403: approvals.Failed, 408: approvals.Unclear, 502: approvals.Unclear} {
		d.mu.Lock()
		d.status = status
		d.mu.Unlock()
		d.allow(t, d.ask(t, mine("main"), deleteTask))
		d.reported(t, state)
	}
	// An answer to an earlier version of the account must not reach a new one.
	r := d.ask(t, mine("main"), deleteTask)
	if _, err := d.store.update("todoist", func(c *Connection) error { c.Account = "other@example.com"; return nil }); err != nil {
		t.Fatal(err)
	}
	before := len(d.sent())
	d.allow(t, r)
	d.reported(t, approvals.Failed)
	if len(d.sent()) != before {
		t.Error("the change was made in another account")
	}
}

func TestFailuresHiddenInAGoodStatus(t *testing.T) {
	for _, c := range []struct {
		service, url, body string
		want               error // nil means done
		unclear            bool
	}{
		{service: "slack", url: "https://slack.com/api/chat.postMessage", body: `{"ok":true}`},
		{service: "slack", url: "https://slack.com/api/chat.postMessage", body: `{"ok":false,"error":"channel_not_found"}`, want: approvals.ErrNotMade},
		{service: "slack", url: "https://slack.com/api/chat.postMessage", body: `{"ok":false,"error":"fatal_error"}`, unclear: true},
		{service: "linear", url: "https://api.linear.app/graphql", body: `{"data":{"x":1}}`},
		{service: "linear", url: "https://api.linear.app/graphql", body: `{"errors":[{"message":"unknown field"}]}`, want: approvals.ErrNotMade},
		{service: "linear", url: "https://api.linear.app/graphql", body: `{"data":null,"errors":[{"message":"later"}]}`, unclear: true},
	} {
		err := settled(c.service, c.url, 200, []byte(c.body))
		if c.want != nil && !errors.Is(err, c.want) || c.want == nil && (err != nil) != c.unclear || c.unclear && errors.Is(err, approvals.ErrNotMade) {
			t.Errorf("%s: %v", c.body, err)
		}
	}
}

func TestNarrowerAccessWithdrawsWhatWaits(t *testing.T) {
	read, ask := ReadOnly, Ask
	for name, change := range map[string]func(*testing.T, *deskFixture) error{
		"only read": func(t *testing.T, d *deskFixture) error {
			_, err := d.Update(t.Context(), "todoist", Input{Access: &read})
			return err
		},
		"another account": func(t *testing.T, d *deskFixture) error {
			d.mu.Lock()
			d.account = "other@example.com"
			d.mu.Unlock()
			_, err := d.Update(t.Context(), "todoist", Input{Values: map[string]string{"token": "second"}})
			return err
		},
		"removed": func(t *testing.T, d *deskFixture) error { return d.Remove(t.Context(), "todoist") },
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			r := d.ask(t, mine("main"), deleteTask)
			label := "Mine"
			if _, err := d.Update(t.Context(), "todoist", Input{Name: &label, Access: &ask}); err != nil {
				t.Fatal(err)
			}
			d.waiting(t) // Another setting leaves it alone.
			if err := change(t, d); err != nil {
				t.Fatal(err)
			}
			if out := d.reported(t, approvals.Refused); out.AnsweredBy != approvals.ByWithdrawal || out.Outcome == "" {
				t.Errorf("%+v", out)
			}
			if _, err := d.approvals.Answer(r.ID, r.Hash, true); !errors.Is(err, approvals.ErrAnswered) {
				t.Error(err)
			}
			if len(d.sent()) != 0 {
				t.Error(d.sent())
			}
		})
	}
}

func TestToolServerChangesWaitToo(t *testing.T) {
	d := newDesk(t)
	ask := Ask
	if _, err := d.Add(t.Context(), Input{Service: "notion", Method: SignIn, Access: &ask}); err != nil {
		t.Fatal(err)
	}
	try := func(scope Scope, readOnly bool) error {
		return d.Guard(scope)(t.Context(), "notion", mcpclient.ToolDefinition{RawName: "create_page", ReadOnly: readOnly}, json.RawMessage(`{"title":"Trip"}`))
	}
	worker := mine("travel")
	worker.Origin.Task, worker.Unattended = "task-1", true
	if err := try(worker, true); err != nil {
		t.Error("a lookup was held", err)
	}
	for _, c := range []struct {
		fail  error
		state string
	}{{nil, approvals.Done}, {errors.New("lost"), approvals.Unclear}, {approvals.ErrNotMade, approvals.Failed}} {
		d.mu.Lock()
		d.tools, d.toolErr = nil, c.fail
		d.mu.Unlock()
		err := try(worker, false)
		var held interface{ ToolResult() string }
		if !errors.As(err, &held) || held.ToolResult() != approvals.WaitText {
			t.Fatal(err)
		}
		r := d.waiting(t)
		if r.Chat != "travel" || r.Task != "task-1" || r.Connection != "notion" || !strings.Contains(r.Detail, "create_page") || !strings.Contains(r.Detail, "Trip") {
			t.Fatalf("%+v", r)
		}
		d.allow(t, r)
		d.reported(t, c.state)
		d.mu.Lock()
		if !slices.Equal(d.tools, []string{`notion create_page {"title":"Trip"}`}) {
			t.Error(d.tools)
		}
		d.mu.Unlock()
	}
}

// An app from the market has no turn in its chat: its job may have ended when the owner answers.
func TestToolServerChangesOfAnAppFollowItsScope(t *testing.T) {
	d := newDesk(t)
	write := Write // AskAlways also asks where the owner allows changes without asking.
	if _, err := d.Add(t.Context(), Input{Service: "notion", Method: SignIn, Access: &write}); err != nil {
		t.Fatal(err)
	}
	scope := Scope{Connections: []string{"notion"}, ReadOnly: true, Unattended: true, AskAlways: true, Origin: approvals.Origin{Chat: "app-chat", Task: "app-1"}}
	try := func(readOnly bool) error {
		return d.Guard(scope)(t.Context(), "notion", mcpclient.ToolDefinition{RawName: "create_page", ReadOnly: readOnly}, json.RawMessage(`{"title":"Trip"}`))
	}
	if err := try(true); err != nil {
		t.Error("a lookup was refused", err)
	}
	var held interface{ ToolResult() string }
	if err := try(false); err == nil || errors.As(err, &held) {
		t.Errorf("a change was not refused: %v", err)
	}
	if list, err := d.approvals.Waiting(); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	scope.ReadOnly = false
	if err := try(false); !errors.As(err, &held) || held.ToolResult() != approvals.WaitText {
		t.Fatalf("a change was not held: %v", err)
	}
	r := d.waiting(t)
	if r.Chat != "app-chat" || r.Task != "app-1" || r.Connection != "notion" || len(d.tools) != 0 {
		t.Fatalf("%+v %v", r, d.tools)
	}
	d.allow(t, r)
	d.reported(t, approvals.Done)
	if !slices.Equal(d.tools, []string{`notion create_page {"title":"Trip"}`}) {
		t.Error(d.tools)
	}
}

// The owner decides on every change of such an app, also one that others make without asking.
func TestAnAppAsksBeforeChangesThatCanBeUndone(t *testing.T) {
	d := newDesk(t)
	const addLabel = `{"connection":"todoist","method":"POST","url":"https://api.todoist.com/api/v1/labels","body":{"name":"home"},"reason":"Sort the tasks"}`
	const added = `POST /api/v1/labels {"name":"home"}`
	app := Scope{Connections: []string{"todoist"}, Unattended: true, AskAlways: true, Origin: approvals.Origin{Chat: "app-chat", Task: "app-1"}}
	others := app
	others.AskAlways, others.AskFirst = false, true
	want := []string{}
	for _, access := range []string{Ask, Write} {
		if _, err := d.Update(t.Context(), "todoist", Input{Access: &access}); err != nil {
			t.Fatal(err)
		}
		r := d.ask(t, app, addLabel)
		if r.Chat != "app-chat" || r.Task != "app-1" || r.Connection != "todoist" || !strings.Contains(r.Detail, "/api/v1/labels") {
			t.Fatalf("%s: %+v", access, r)
		}
		d.allow(t, r)
		d.reported(t, approvals.Done)
		if _, err := d.call(t, others, addLabel); err != nil {
			t.Fatal(access, err)
		}
		if want = append(want, added, added); !slices.Equal(d.sent(), want) {
			t.Fatalf("%s: %v", access, d.sent())
		}
	}
	read := ReadOnly
	if _, err := d.Update(t.Context(), "todoist", Input{Access: &read}); err != nil {
		t.Fatal(err)
	}
	if out, err := d.call(t, app, addLabel); err == nil || len(d.sent()) != len(want) {
		t.Fatal("an app got past a connection that only reads", out)
	}
}
