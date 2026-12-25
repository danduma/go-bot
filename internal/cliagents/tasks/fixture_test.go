package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/testsupport/clifixture"
)

// accounts are Codex accounts whose processes replay recordings, one for each process.
type accounts struct {
	t          *testing.T
	mu         sync.Mutex
	recordings map[string][]string
	out        map[string]bool   // cannot sign in any more
	names      map[string]string // other names of models
	opened     []cliagents.OpenSession
	live, most int // processes that are open now, and at most
	// tape chooses the recording instead, for tests where any idle process can be closed.
	tape func(cliagents.OpenSession) string
}

// process counts as live until it is closed, or has ended by itself.
type process struct {
	driver.Conn
	ended func()
}

func (p process) Close() error {
	defer p.ended()
	return p.Conn.Close()
}

func (a *accounts) processes() (live, most int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.live, a.most
}

func (a *accounts) Pick(_ context.Context, r cliagents.Request) (cliagents.Picked, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if model := a.names[r.Model]; model != "" {
		r.Model = model
	}
	if r.CLI == cliagents.Claude && len(a.recordings["claude"]) > 0 {
		return cliagents.Picked{Account: cliagents.Account{ID: "claude", Name: "CLAUDE", CLI: cliagents.Claude, Enabled: true}, Model: r.Model}, nil
	}
	for _, id := range []string{"first", "second"} {
		if (r.Account == "" || r.Account == id) && !a.out[id] && !slices.Contains(r.Tried, id) && (r.CLI == "" || r.CLI == cliagents.Codex) {
			return cliagents.Picked{Account: cliagents.Account{ID: id, Name: strings.ToUpper(id), CLI: cliagents.Codex, Enabled: true}, Model: r.Model}, nil
		}
	}
	return cliagents.Picked{}, &cliagents.NoneUsable{Failure: &enginebridge.Error{Code: driver.SignInNeeded, Message: "nobody is signed in"}}
}

func (a *accounts) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	a.mu.Lock()
	a.opened = append(a.opened, o)
	id := o.Picked.Account.ID
	left := a.recordings[id]
	if a.tape != nil {
		left = []string{a.tape(o)}
	}
	if len(left) == 0 {
		a.mu.Unlock()
		return nil, fmt.Errorf("unexpected process of the account %s", id)
	}
	if a.tape == nil {
		a.recordings[id] = left[1:]
	}
	a.mu.Unlock()
	environment := clifixture.Environment(a.t, left[0])
	var cli driver.Driver = driver.Codex{}
	if o.Picked.Account.CLI == cliagents.Claude {
		cli = driver.Claude{}
	}
	conn, err := cli.Open(ctx, driver.Options{SessionID: o.SessionID, Workspace: o.Workspace, Context: o.Context,
		Process: func(context.Context) (driver.Lease, error) { return driver.Lease{Environment: environment}, nil }})
	if err != nil {
		return nil, err
	}
	if o.Picked.Account.CLI == cliagents.Claude {
		conn = claudeRecord{conn, environment.Private}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.live++
	a.most = max(a.most, a.live)
	return &cliagents.Connection{Conn: process{conn, sync.OnceFunc(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.live--
	})}}, nil
}

func (*accounts) Observe(string, driver.Event)                 {}
func (*accounts) RanOut(string, string, time.Time)             {}
func (*accounts) Forget(context.Context, string, string) error { return nil }
func (*accounts) Activity() (bool, time.Time)                  { return false, time.Time{} }

func (a *accounts) openedWith(t *testing.T, at int) cliagents.OpenSession {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.opened) <= at {
		t.Fatalf("only %d processes were started", len(a.opened))
	}
	return a.opened[at]
}

// claudeRecord writes the row that the real Claude keeps of a message.
type claudeRecord struct {
	driver.Conn
	private string
}

func (c claudeRecord) Send(ctx context.Context, m driver.Message) error {
	folder := filepath.Join(c.private, "projects", "-work")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	row, _ := json.Marshal(map[string]any{"type": "user", "uuid": m.ID, "sessionId": c.SessionID(), "message": map[string]any{"content": m.Text}})
	if err := os.WriteFile(filepath.Join(folder, c.SessionID()+".jsonl"), append(row, '\n'), 0o600); err != nil {
		return err
	}
	return c.Conn.Send(ctx, m)
}

const opening = `{"in":{"id":1,"jsonrpc":"2.0","method":"initialize","params":"$_"}}
{"out":{"id":1,"result":{}}}
{"in":{"jsonrpc":"2.0","method":"initialized"}}
{"in":{"id":2,"jsonrpc":"2.0","method":"thread/%s","params":{"...":true}}}
{"out":{"id":2,"result":{"thread":{"id":"fixture"}}}}
`

// session records a process that starts a conversation, and resumed one that goes on in it.
func session(t *testing.T, steps ...string) string { return record(t, "start", steps) }
func resumed(t *testing.T, steps ...string) string { return record(t, "resume", steps) }

func record(t *testing.T, method string, steps []string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cli.jsonl")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(opening, method)+strings.Join(steps, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// begin is the start of the turn that request number id asks for.
func begin(id int) string {
	return strings.ReplaceAll(`{"in":{"id":#,"jsonrpc":"2.0","method":"turn/start","params":{"clientUserMessageId":"$m#","...":true}}}
{"out":{"id":#,"result":{"turn":{"id":"turn-#"}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"turn-#"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-#","item":{"type":"userMessage","id":"user-#","clientId":"$m#"}}}}
`, "#", fmt.Sprint(id))
}

// steered is a message, by request number id, that joins the turn of an earlier one.
func steered(id, turn int) string {
	return strings.NewReplacer("#", fmt.Sprint(id), "@", fmt.Sprint(turn)).Replace(`{"in":{"id":#,"jsonrpc":"2.0","method":"turn/steer","params":{"clientUserMessageId":"$m#","expectedTurnId":"turn-@","...":true}}}
{"out":{"id":#,"result":{"turnId":"turn-@"}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-@","item":{"type":"userMessage","id":"user-#","clientId":"$m#"}}}}
`)
}

func end(turn int, answer string) string {
	return fmt.Sprintf(`{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-%[1]d","item":{"type":"agentMessage","id":"answer-%[1]d","text":%[2]q}}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-%[1]d","status":"completed"}}}}
`, turn, answer)
}

func interrupted(id, turn int) string {
	return fmt.Sprintf(`{"in":{"id":%d,"jsonrpc":"2.0","method":"turn/interrupt","params":"$_"}}
{"out":{"id":%d,"result":{}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-%d","status":"interrupted"}}}}
`, id, id, turn)
}

// gate holds a recording until open is called.
func gate(t *testing.T) (step string, open func()) {
	path := filepath.Join(t.TempDir(), "open")
	return fmt.Sprintf("{\"until\":%q}\n", path), func() {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Error(err)
		}
	}
}

type told struct {
	task   Task
	notice cliagent.Notice
}

func (n told) text() string {
	if n.notice.Output == nil || len(n.notice.Output.Content) == 0 {
		return ""
	}
	return n.notice.Output.Content[0].Text
}

// host is one life of the service and its engine, over folders that outlive it.
type host struct {
	*Service
	t         *testing.T
	accounts  *accounts
	engine    *cliagent.Engine
	mu        sync.Mutex
	told      []told
	withdrawn []string
	events    []string
	notes     string
	late      func(context.Context) error // holds up all notices, or fails them; may be nil
	stop      func()
}

func start(t *testing.T, root string, a *accounts) *host {
	t.Helper()
	h := &host{t: t, accounts: a}
	a.t = t
	folders := cliagents.Folders{Root: root}
	service, err := Open(Options{Folders: folders, Programs: clifixture.Unconfined{}, Pick: a.Pick,
		Context: func(context.Context, Task) (string, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.notes, nil
		},
		Withdraw: func(task, _ string) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.withdrawn = append(h.withdrawn, task)
			return nil
		},
		Publish: func(name string, data any) {
			h.mu.Lock()
			defer h.mu.Unlock()
			switch data := data.(type) {
			case Event:
				h.events = append(h.events, name+" "+data.Task)
			case PeerEvent:
				h.events = append(h.events, name+" "+data.From+" "+data.To)
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	h.Service = service
	notice := service.Notice(func(_ context.Context, task Task, n cliagent.Notice) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.told = append(h.told, told{task, n})
		return nil
	})
	h.engine, err = cliagent.Open(t.Context(), cliagent.Options{Root: folders.Session(""), Backend: a, Relayed: service.Relayed, Began: service.Began,
		Notify: func(ctx context.Context, n cliagent.Notice) error {
			h.mu.Lock()
			late := h.late
			h.mu.Unlock()
			if late != nil {
				if err := late(ctx); err != nil {
					return err
				}
			}
			return notice(ctx, n)
		}})
	if err != nil {
		t.Fatal(err)
	}
	h.stop = sync.OnceFunc(func() {
		if err := h.engine.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(h.stop)
	if err := service.Attach(t.Context(), h.engine); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *host) news() []told {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.told)
}

// answers are the results that a chat was told of.
func (h *host) answers() (texts []string) {
	for _, n := range h.news() {
		if text := n.text(); text != "" {
			texts = append(texts, text)
		}
	}
	return texts
}

func (h *host) begin(in Start) Started {
	h.t.Helper()
	started, err := h.Start(h.t.Context(), in)
	if err != nil {
		h.t.Fatal(err)
	}
	return started
}

func (h *host) state(id string) string {
	h.t.Helper()
	list, err := h.List(h.t.Context(), "")
	if err != nil {
		h.t.Fatal(err)
	}
	for _, status := range list {
		if status.Task.ID == id {
			return status.State
		}
	}
	return ""
}

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for limit := time.Now().Add(15 * time.Second); !is(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(limit) {
			t.Fatal("not in time: " + what)
		}
	}
}

func git(t *testing.T, folder string, arguments ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", folder, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, arguments...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", arguments, err, output)
	}
	return strings.TrimSpace(string(output))
}

// repository has one commit with a file and a folder.
func repository(t *testing.T) string {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git(t, folder, "init", "-q", "-b", "main")
	write(t, filepath.Join(folder, "web", "page.txt"), "one")
	git(t, folder, "add", ".")
	git(t, folder, "commit", "-q", "-m", "first")
	return folder
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func missing(path string) bool {
	_, err := os.Stat(path)
	return os.IsNotExist(err)
}
