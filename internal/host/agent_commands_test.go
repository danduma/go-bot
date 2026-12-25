package host

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/harness/agentpreset"
	"kami/internal/cliagents"
	"kami/internal/cliagents/tasks"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/hostruntime"
	"kami/internal/inputattachments"
	"kami/internal/kamitools"
	"kami/internal/testsupport/clifixture"
)

// benchCodex signs in when the test writes the file page, tells of its quota, and can be
// run by hand.
const benchCodex = `#!/bin/sh
case "$*" in *--version*) echo VERSION; exit;; *by-hand*) echo "$*"; pwd; cat "$CODEX_HOME/auth.json"; echo "$GIVEN"; cat; exit 3;; esac
cd "$CODEX_HOME"; while read -r line; do
id=$(printf %s "$line" | sed 's/.*"id":\([0-9]*\).*/\1/')
say() { echo "{\"id\":$id,\"result\":$1}"; }
who=$(cat auth.json 2>/dev/null)
case "$line" in
*'"initialize"'*) say '{"userAgent":"stand-in"}';;
*account/login/start*)
  say '{"type":"chatgptDeviceCode","loginId":"L","verificationUrl":"https://auth.openai.com/codex/device","userCode":"ABCD-EFGH"}'
  until [ -f page ]; do sleep 0.02; done
  mv page auth.json
  echo '{"method":"account/login/completed","params":{"loginId":"L","success":true,"error":null}}';;
*account/read*) if [ -n "$who" ]; then say "{\"account\":{\"type\":\"chatgpt\",\"email\":\"$who\",\"planType\":\"plus\"},\"userId\":\"user $who\"}"; else say '{"account":null}'; fi;;
*account/logout*) rm auth.json; say '{}';;
*account/rateLimits/read*) say '{"rateLimits":{"limitId":"codex","planType":"plus","primary":{"usedPercent":10,"windowDurationMins":300,"resetsAt":4000000000}}}';;
*model/list*) say '{"data":[{"id":"first","displayName":"First"}]}';;
esac; done
`

// onAccount is the recorded Codex on an account of the bench.
type onAccount struct {
	recordedCodex
	account *atomic.Pointer[cliagents.Account]
}

func (b onAccount) Pick(context.Context, cliagents.Request) (cliagents.Picked, error) {
	return cliagents.Picked{Account: *b.account.Load()}, nil
}

// agentBench is a Host with real accounts, installs, engine and socket. Only the vendors and
// their programs are stand-ins.
type agentBench struct {
	*testing.T
	root     string
	registry *clifixture.Registry
	host     *hostCLIAgents
	account  *atomic.Pointer[cliagents.Account]
	native   *hostruntime.NativeHost
	chat     string
	shells   *chatShells
	socket   string
	routes   http.Handler

	mu   sync.Mutex
	told []string
}

func newAgentBench(t *testing.T, tape string) *agentBench {
	t.Helper()
	native, chat := parentChat(t)
	b := &agentBench{T: t, root: t.TempDir(), registry: clifixture.NewRegistry(t), account: &atomic.Pointer[cliagents.Account]{}, native: native, chat: chat, shells: &chatShells{}}
	b.account.Store(&cliagents.Account{ID: "recorded", CLI: cliagents.Codex, Enabled: true})
	publish := func(name string, _ any) { b.mu.Lock(); b.told = append(b.told, name); b.mu.Unlock() }
	folders := cliagents.Folders{Root: b.root}
	store, err := cliagents.OpenStore(folders.State())
	b.must(err)
	installs, err := cliagents.OpenInstalls(t.Context(), cliagents.InstallOptions{Folders: folders, Store: store, Programs: clifixture.Unconfined{}, Client: b.registry.Client,
		Tell: func(e cliagents.Event) { publish(e.Name, e) }})
	b.must(err)
	t.Cleanup(installs.Close)
	environments := cliagents.Environments{Folders: folders, Programs: clifixture.Unconfined{}, Home: func(bool) []string { return []string{"PATH=/usr/bin:/bin"} }}
	accounts := cliagents.OpenAccounts(t.Context(), cliagents.AccountsOptions{Installs: installs, Environments: environments, Models: cliagents.NewModelLists(installs, environments), Tell: publish})
	t.Cleanup(accounts.Close)

	backend := onAccount{recordedCodex{t, tape}, b.account}
	options := taskChat(native, inputattachments.Store{})
	options.Root, options.Backend = folders.Session(""), backend
	b.host = &hostCLIAgents{Manager: &cliagents.Manager{Accounts: accounts}}
	b.host.Engine, b.host.Tasks, err = openTasks(t.Context(), options, tasks.Options{Folders: folders, Programs: clifixture.Unconfined{}, Home: func(bool) []string { return nil }, Pick: backend.Pick, Publish: publish}, taskHooks{Deliver: deliverTaskNews(native, nil)})
	b.must(err)
	t.Cleanup(func() { _ = b.host.Engine.Close(context.Background()) })

	b.shells.open(chat, b.desk(chat), nil)
	b.listen(nil)
	b.routes = agentRoutes(b.root, b.host, b.shells, native, func() string { return chat })
	return b
}

func (b *agentBench) must(err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

func (b *agentBench) desk(chat string) taskDesk {
	return taskDesk{host: func() *hostCLIAgents { return b.host }, chat: chat, workspace: b.TempDir()}
}

// listen opens the socket, where selection says what agents may use.
func (b *agentBench) listen(selection func(context.Context, cliagent.ToolSession) (agentpreset.Selection, error)) {
	b.Helper()
	folder, err := os.MkdirTemp("/tmp", "kami-cli14-")
	b.must(err)
	b.Cleanup(func() { _ = os.RemoveAll(folder) })
	b.socket = filepath.Join(folder, "s")
	listener, err := listenPrivately(b.socket, kamitools.WithAgents(func(ctx context.Context, token string) (kamitools.AgentCommands, error) {
		return b.host.commands(ctx, token, b.shells, selection)
	}, http.NotFoundHandler()))
	b.must(err)
	b.Cleanup(func() { _ = listener.Close() })
}

func (b *agentBench) publish(version string) {
	b.Helper()
	spec, err := cliagents.SpecOf(cliagents.Codex)
	b.must(err)
	program, err := spec.Program("", runtime.GOARCH)
	b.must(err)
	platform := map[string]string{"amd64": "linux-x64", "arm64": "linux-arm64"}[runtime.GOARCH]
	b.registry.Answer("https://registry.npmjs.org/@openai/codex/latest", map[string]string{"name": "@openai/codex", "version": version})
	b.registry.Publish("@openai/codex", version+"-"+platform, map[string]clifixture.File{"package.json": {Content: "{}"},
		strings.TrimPrefix(program, "package/"): {Program: true, Content: strings.ReplaceAll(benchCodex, "VERSION", version)}})
}

// ofChat is the shell of a chat, and ofTask that of an agent.
func (b *agentBench) ofChat(chat string) *kamitools.Client {
	b.Helper()
	token, _ := strings.CutPrefix(b.shells.environment(chat, b.socket)[0], kamitools.SessionEnv+"=")
	return kamitools.NewClient(b.socket, token)
}

func (b *agentBench) ofTask(id string) *kamitools.Client {
	b.Helper()
	var token string
	eventually(b.T, "the agent works", func() bool {
		session, err := b.host.Engine.ToolSessionFor(b.Context(), enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: id})
		token = session.Token
		return err == nil
	})
	return kamitools.NewClient(b.socket, token)
}

func (b *agentBench) run(c *kamitools.Client, arguments map[string]any) string {
	b.Helper()
	value, err := c.Agents(b.Context(), "run", arguments)
	b.must(err)
	var started struct {
		ID string `json:"agent_id"`
	}
	b.must(json.Unmarshal(value, &started))
	return started.ID
}

func (b *agentBench) task(id string) tasks.Task {
	b.Helper()
	task, found := b.host.Tasks.Task(id)
	if !found {
		b.Fatal("no task", id)
	}
	return task
}

func refused(t *testing.T, err error, why string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), why) {
		t.Errorf("%v; want one about %q", err, why)
	}
}

func work(prompt string) map[string]any {
	return map[string]any{"description": prompt, "job": "Operations", "prompt": prompt}
}

func TestAChatsShellDirectsItsOwnTasks(t *testing.T) {
	tape, finish := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	other := uuid.NewString()
	b.shells.open(other, b.desk(other), nil)
	mine, others := b.ofChat(b.chat), b.ofChat(other)
	id := b.run(mine, work("Tidy up")) // While its turn is held, so it did not wait.
	if task := b.task(id); task.Parent != b.chat {
		t.Fatalf("%+v", task)
	}
	for name, arguments := range map[string]map[string]string{"read": {"task": id}, "stop": {"task": id}, "send": {"task": id, "message": "Stop."}} {
		if _, err := others.Agents(t.Context(), name, arguments); err == nil {
			t.Errorf("another chat could %s the task", name)
		}
	}
	if value, err := others.Agents(t.Context(), "status", struct{}{}); err != nil || strings.Contains(string(value), id) {
		t.Fatal(string(value), err)
	}
	if value, err := mine.Agents(t.Context(), "status", struct{}{}); err != nil || !strings.Contains(string(value), id) {
		t.Fatal(string(value), err)
	}
	finish()
	eventually(t, "the chat hears of it", func() bool { return strings.Contains(chatSaid(t, b.native, b.chat), "Done.") })
	if value, err := mine.Agents(t.Context(), "read", map[string]string{"task": id}); err != nil || !strings.Contains(string(value), `"result":"Done."`) {
		t.Fatal(string(value), err)
	}

	b.shells.deleted(b.chat)
	_, err := mine.Agents(t.Context(), "status", struct{}{})
	refused(t, err, "session is over")
	_, err = kamitools.NewClient(b.socket, "made up").Agents(t.Context(), "status", struct{}{})
	refused(t, err, "session is over")
}

func TestWhatIsTurnedOffStaysOffInTheShell(t *testing.T) {
	tape, _ := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	var names []string
	for _, tool := range b.desk(b.chat).tools(agentpreset.Selection{}) {
		names = append(names, tool.Spec().Name)
	}
	for command, tool := range commandTools {
		if !slices.Contains(names, tool) {
			t.Errorf("%s goes with %s, which is no tool", command, tool)
		}
	}
	allowed := agentpreset.Selection{} // Everything.
	b.shells.open(b.chat, b.desk(b.chat), func(context.Context) (agentpreset.Selection, error) { return allowed, nil })
	client := b.ofChat(b.chat)
	if _, err := client.Agents(t.Context(), "status", struct{}{}); err != nil {
		t.Fatal(err)
	}
	allowed = channelLikeSelection()
	for command := range commandTools {
		var err error
		if command == "shell" {
			_, err = client.Shell(t.Context(), kamitools.ShellRequest{Default: "codex", Folder: "/"}, nil, os.Stdout, os.Stderr)
		} else {
			_, err = client.Agents(t.Context(), command, struct{}{})
		}
		refused(t, err, "turned off")
	}
	_, err := client.Agents(t.Context(), "remove", struct{}{})
	refused(t, err, "no command")
}

// channelLikeSelection allows one tool that has nothing to do with agents.
func channelLikeSelection() agentpreset.Selection {
	return agentpreset.Selection{AllowNames: &[]string{"readfile"}}
}

func TestATaskOfAnAgentKeepsItsBounds(t *testing.T) {
	tape, finish := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	folder, more := t.TempDir(), t.TempDir()
	approval := tasks.Approval{Duties: []string{"duties/tidy.md"}, AskFirst: true}
	started, err := b.host.Tasks.Start(t.Context(), tasks.Start{Asker: b.chat, Workspace: folder, AlsoWrite: []string{more}, Environment: map[string]string{"GIVEN": "yes"}, ReadOnly: true,
		Approval: approval, Place: tasks.Place{Topic: "garden"}, Job: "Operations", Description: "Lead", Prompt: "Work."})
	b.must(err)
	lead := b.task(started.Task.ID)
	agent := b.ofTask(lead.ID)
	id := b.run(agent, work("Look up the plants"))
	task := b.task(id)
	if task.Parent != b.chat || !slices.Contains(task.Askers, lead.ID) || !task.ReadOnly || !task.AskFirst || !slices.Equal(task.Duties, approval.Duties) || task.Place.Topic != "garden" || task.Workspace != lead.Workspace {
		t.Fatalf("%+v", task)
	}
	session, err := b.host.Engine.ToolSessionFor(t.Context(), enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: id})
	if err != nil || !slices.Contains(session.Options.AlsoWrite, more) || session.Options.Environment["GIVEN"] != "yes" || !session.Options.ReadOnly {
		t.Fatalf("%+v %v", session.Options, err)
	}
	elsewhere := work("Look around")
	elsewhere["cwd"] = more
	_, err = agent.Agents(t.Context(), "run", elsewhere)
	refused(t, err, "own folder")

	// It directs what it started, and nothing else: not itself, and not what its chat started.
	if _, err := agent.Agents(t.Context(), "read", map[string]string{"task": id}); err != nil {
		t.Fatal(err)
	}
	chats := b.run(b.ofChat(b.chat), work("Something else"))
	for _, foreign := range []string{lead.ID, chats} {
		if _, err := agent.Agents(t.Context(), "stop", map[string]string{"task": foreign}); err == nil {
			t.Errorf("stopped %s", foreign)
		}
	}
	helper, err := b.host.Tasks.Start(t.Context(), tasks.Start{Asker: b.chat, Workspace: folder, OneOff: true, Job: "Operations", Description: "Step", Prompt: "Work."})
	b.must(err)
	_, err = b.ofTask(helper.Task.ID).Agents(t.Context(), "run", work("More"))
	refused(t, err, "workflow")
	finish()
	eventually(t, "the chat hears of the agent's task", func() bool { return strings.Contains(chatSaid(t, b.native, b.chat), "Look up the plants") })
}

func TestAnAgentUsesOnlyWhatItsChatMay(t *testing.T) {
	tape, _ := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	id := b.run(b.ofChat(b.chat), work("Tidy up"))
	var parent string
	b.listen(func(_ context.Context, session cliagent.ToolSession) (agentpreset.Selection, error) {
		parent = session.Options.Parent
		return channelLikeSelection(), nil
	})
	_, err := b.ofTask(id).Agents(t.Context(), "run", work("More"))
	refused(t, err, "turned off")
	if parent != b.chat {
		t.Fatalf("asked for the access of %q", parent)
	}
}

// What a duty's turn left running in the background still asks first in a later turn.
func TestAJobOfADutyStartsTasksThatAskFirst(t *testing.T) {
	tape, _ := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	desk, turn := b.desk(b.chat), tasks.Approval{Duties: []string{"duties/a.md"}}
	desk.approval = func(context.Context) tasks.Approval { return turn }
	b.shells.open(b.chat, desk, nil)
	if task := b.task(b.run(b.ofChat(b.chat), work("One"))); !slices.Equal(task.Duties, turn.Duties) || task.AskFirst {
		t.Fatalf("%+v", task)
	}
	b.shells.leaves(b.chat, tasks.Approval{Duties: []string{"duties/b.md"}, AskFirst: true})
	if task := b.task(b.run(b.ofChat(b.chat), work("Two"))); !task.AskFirst || len(task.Duties) != 2 {
		t.Fatalf("%+v", task)
	}
}

func TestTheShellRunsACLIOnAnAccount(t *testing.T) {
	tape, _ := heldTurn(t, "start", "Done.")
	b := newAgentBench(t, tape)
	b.publish("1.0.0")
	first, second := b.signIn("Work", "anna"), b.signIn("Home", "ben")
	client := b.ofChat(b.chat)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	b.must(err)
	shell := func(c *kamitools.Client, r kamitools.ShellRequest) string {
		t.Helper()
		r.Folder, r.Arguments = folder, []string{"by-hand", "a b"}
		var out, errOut bytes.Buffer
		code, err := c.Shell(t.Context(), r, strings.NewReader("typed"), &out, &errOut)
		if err != nil || code != 3 {
			t.Fatal(code, err, errOut.String())
		}
		return out.String()
	}
	if out := shell(client, kamitools.ShellRequest{Account: "Home"}); !strings.Contains(out, "by-hand a b\n"+folder+"\nben") || !strings.HasSuffix(out, "typed") {
		t.Fatal(out)
	}
	if out := shell(client, kamitools.ShellRequest{Default: "codex"}); !strings.Contains(out, "\nanna") {
		t.Fatal(out)
	}
	b.must(b.host.Manager.Accounts.Reorder([]string{second, first}))
	if out := shell(client, kamitools.ShellRequest{Default: "codex"}); !strings.Contains(out, "\nben") {
		t.Fatal(out)
	}
	// The shell of an agent has the variables of its task.
	started, err := b.host.Tasks.Start(t.Context(), tasks.Start{Asker: b.chat, Workspace: folder, Environment: map[string]string{"GIVEN": "from the task"}, Job: "Operations", Description: "Lead", Prompt: "Work."})
	b.must(err)
	if out := shell(b.ofTask(started.Task.ID), kamitools.ShellRequest{Account: first}); !strings.Contains(out, "anna") || !strings.Contains(out, "from the task") {
		t.Fatal(out)
	}
	for _, wrong := range []kamitools.ShellRequest{{Folder: folder}, {Folder: folder, Account: "Work", Default: "codex"}, {Folder: "here", Account: "Work"}, {Folder: folder, Account: "Nobody"}} {
		if _, err := client.Shell(t.Context(), wrong, nil, os.Stdout, os.Stderr); err == nil {
			t.Errorf("ran %+v", wrong)
		}
	}
}

func (b *agentBench) signIn(name, who string) string {
	b.Helper()
	attempt, err := b.host.Manager.Accounts.SignIn(cliagents.SignInRequest{CLI: cliagents.Codex, Name: name})
	b.must(err)
	return b.finishSignIn(attempt, who)
}

// finishSignIn is the person on the vendor's page.
func (b *agentBench) finishSignIn(attempt cliagents.SignInAttempt, who string) string {
	b.Helper()
	state := func(want cliagents.SignInState) func() bool {
		return func() bool {
			now, err := b.host.Manager.Accounts.Attempt(attempt.ID)
			b.must(err)
			if now.State == cliagents.SignInFailed {
				b.Fatalf("%+v", now)
			}
			return now.State == want
		}
	}
	eventually(b.T, "the sign-in waits", state(cliagents.WaitingForYou))
	page := filepath.Join((cliagents.Folders{Root: b.root}).Account(cliagents.Account{ID: attempt.AccountID, CLI: cliagents.Codex}), "page")
	b.must(os.WriteFile(page+".part", []byte(who), 0o600))
	b.must(os.Rename(page+".part", page))
	eventually(b.T, "the sign-in is done", state(cliagents.SignInDone))
	return attempt.AccountID
}

// ask does a request of the owner's app.
func (b *agentBench) ask(method, path, body string, status int) map[string]any {
	b.Helper()
	out := httptest.NewRecorder()
	b.routes.ServeHTTP(out, httptest.NewRequestWithContext(b.Context(), method, "/v1/agents"+path, strings.NewReader(body)))
	if out.Code != status {
		b.Fatalf("%s %s: %d %s, want %d", method, path, out.Code, out.Body, status)
	}
	if status == http.StatusNoContent || out.Body.Len() == 0 {
		return nil
	}
	var value map[string]any
	if err := json.Unmarshal(out.Body.Bytes(), &value); err != nil {
		b.Fatalf("%s %s: %v %s", method, path, err, out.Body)
	}
	return value
}
