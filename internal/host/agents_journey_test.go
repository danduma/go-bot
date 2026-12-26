package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/internal/approvals"
	"kami/internal/authorization"
	"kami/internal/board"
	"kami/internal/cliagents"
	"kami/internal/cliagents/tasks"
	"kami/internal/connectors"
	"kami/internal/hostruntime"
	"kami/internal/httpapi"
	"kami/internal/inputattachments"
	"kami/internal/kamitools"
	"kami/internal/testsupport/clifixture"
	mcpconfig "kami/mcp"
)

// journeyVariable names the built web app. frontend/tests/agentsHostJourney.cjs sets it.
const journeyVariable = "KAMI_AGENTS_JOURNEY"

// TestAgentsJourneyHost is the Host behind that browser journey. The chats, tasks, accounts,
// installs, tool socket, approvals and event stream are the Host's own. Only the vendors
// are stand-ins: their registry, Codex, which plays recordings, Todoist, and the model.
func TestAgentsJourneyHost(t *testing.T) {
	web := os.Getenv(journeyVariable)
	if web == "" {
		t.Skip("only run by frontend/tests/agentsHostJourney.cjs")
	}
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	j := newJourney(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	j.must(err)
	server := &http.Server{Handler: j.handler(web), BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	fmt.Printf("Journey Host ready: http://%s\n", listener.Addr())
	<-ctx.Done()
}

type journey struct {
	*testing.T
	root, stage string // stage has the recordings, and files that let the stand-ins go on
	main, other string
	native      *hostruntime.NativeHost
	desk        *approvalDesk
	agents      *hostCLIAgents
	web         *todoist
	routes      map[string]http.Handler
	chats       http.Handler
}

func (j *journey) must(err error) {
	j.Helper()
	if err != nil {
		j.Fatal(err)
	}
}

func newJourney(t *testing.T) *journey {
	j := &journey{T: t, root: t.TempDir(), stage: t.TempDir(), other: uuid.NewString(), web: &todoist{}}
	registry := clifixture.NewRegistry(t)
	usual := http.DefaultClient
	http.DefaultClient = registry.Client // The Host installs through it, so nothing leaves this computer.
	t.Cleanup(func() { http.DefaultClient = usual })
	j.publishCodex(registry)

	settings, keys := hostTestAccount(t)
	j.main = settings.Snapshot().MainSessionID
	j.native = newBackgroundFixture(t, j.root, j.main, scriptedModel(t, func(_ int, body string) []any { return j.kami(body) }), false).native
	j.native.ReadTitle = func(id string) string {
		if id == j.main {
			return "Kami"
		}
		return "Garden"
	}
	pages, err := board.Open(filepath.Join(j.root, "board.json"))
	j.must(err)
	introduced := true
	j.must(pages.Configure(board.Settings{Introduced: &introduced}))
	j.desk, err = openApprovals(filepath.Join(j.root, "approvals.sqlite"), j.native, pages)
	j.must(err)
	accounts, err := connectors.Open(t.Context(), connectors.Options{Path: filepath.Join(j.root, "connectors.sqlite"), Credentials: keys, Authorization: authorization.New(keys), Transport: j.web, Approvals: j.desk.Service})
	j.must(err)
	t.Cleanup(func() { _ = accounts.Close() })
	j.desk.connections, j.desk.servers = accounts.List, func() []mcpconfig.ManagedServerView { return nil }
	j.desk.mainChat = func() string { return j.main }
	j.must(j.desk.Start())
	t.Cleanup(func() { _ = j.desk.Close(context.Background()) })
	access := connectors.Ask
	_, err = accounts.Add(t.Context(), connectors.Input{Service: "todoist", Values: map[string]string{"token": "synthetic"}, Access: &access})
	j.must(err)

	shells, source := &chatShells{}, &cliToolSource{root: j.root, presets: newHostPresetRegistry(), connectors: accounts}
	t.Cleanup(source.Close)
	j.agents, err = openHostCLIAgents(t.Context(), j.root, clifixture.Unconfined{}, func(bool) []string { return []string{"PATH=/usr/bin:/bin"} }, settings, j.desk.agentEvent,
		taskChat(j.native, inputattachments.Store{}), taskHooks{Deliver: deliverTaskNews(j.native, nil), Shells: shells, Selection: source.selection,
			Withdraw: func(task, why string) error { return j.desk.Withdraw(approvals.Origin{Task: task}, why) }}, source.tools)
	if err != nil || j.agents == nil {
		t.Fatal(j.agents, err)
	}
	t.Cleanup(func() { _ = j.agents.Close(context.Background()) })
	j.desk.agents = j.agents.Manager.Accounts.Status

	build := j.native.Build
	j.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err != nil {
			return nil, err
		}
		desk := taskDesk{host: func() *hostCLIAgents { return j.agents }, chat: id, workspace: runtime.Identity.Workspace, conversation: runtime.DurableSessionEvents, approve: j.desk.Service}
		shells.open(id, desk, nil)
		runtime.Factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
			scope := func() connectors.Scope {
				return connectors.Scope{All: true, Workspace: runtime.Identity.Workspace, Origin: approvals.Origin{Chat: id, Task: turnTask(runtime.OpenTurn())}}
			}
			return append(heldTools(nil, accounts, scope), desk.tools(agentpreset.Selection{})...), nil
		}
		announceQuestions(runtime, pages)
		return runtime, nil
	}
	j.must(j.native.EnsureMainSession(t.Context(), j.main, "en"))
	garden, err := j.native.Activate(t.Context(), j.other, false)
	j.must(err)
	_, err = garden.SubmitText(t.Context(), "How are the roses?")
	j.must(err)
	eventually(t, "the other chat has a reply", func() bool { return strings.Contains(chatSaid(t, j.native, j.other), "The roses are fine.") })

	j.chats = httpapi.NewNativeHostHTTP(j.native, httpapi.NativeWorkerHTTPOptions{HostFilesRoot: j.root, OwnerTyped: j.desk.ownerTyped})
	j.routes = map[string]http.Handler{
		httpapi.AgentsPath: agentRoutes(j.root, j.agents, shells, j.native, j.desk.mainChat),
		waitingPath:        j.desk.handler(), approvals.Path: j.desk.handler(),
		board.Path:      board.NewHandler(board.Handler{Store: pages}),
		connectors.Path: accounts.Handler(),
		"/v1/settings":  &hostAccountHTTP{store: settings, native: j.native},
	}
	return j
}

// handler answers as the Controller and the Host do together.
func (j *journey) handler(web string) http.Handler {
	files := http.FileServer(http.Dir(web))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if action, ok := strings.CutPrefix(path, "/journey/"); ok {
			j.act(w, r, action)
			return
		}
		if !strings.HasPrefix(path, "/v1/") {
			if filepath.Ext(path) == "" {
				r.URL.Path = "/"
			}
			files.ServeHTTP(w, r)
			return
		}
		for prefix, handler := range j.routes {
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				handler.ServeHTTP(w, r)
				return
			}
		}
		switch {
		case strings.HasPrefix(path, "/v1/sessions/") && strings.HasSuffix(path, "/model"):
			j.routes["/v1/settings"].ServeHTTP(w, r)
		case path == "/v1/host/start":
			settingsJSON(w, 200, map[string]string{"mainSessionId": j.main})
		// Apps and plugins have journeys of their own.
		case path == "/v1/apps":
			settingsJSON(w, 200, map[string]any{"apps": []any{}})
		case path == "/v1/topics":
			settingsJSON(w, 200, map[string]any{"topics": []any{}})
		case path == "/v1/host/mcp":
			settingsJSON(w, 200, map[string]any{"status": map[string]any{"servers": []any{}}})
		case strings.HasPrefix(path, "/v1/host/extensions"):
			settingsJSON(w, 200, []any{})
		case strings.HasPrefix(path, "/v1/host/plugins"):
			settingsJSON(w, 200, map[string]any{})
		default:
			j.chats.ServeHTTP(w, r)
		}
	})
}

// act is what the people and programs outside of Kami do: the vendor's page, and the agents.
func (j *journey) act(w http.ResponseWriter, r *http.Request, action string) {
	var in struct {
		Name      string          `json:"name"` // of a file on the stage, or who signs in
		Job       string          `json:"job"`
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments"`
	}
	fail := func(err error) { settingsJSON(w, 500, map[string]string{"error": err.Error()}) }
	if r.Method == http.MethodPost {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(err)
			return
		}
	}
	switch action {
	case "ids":
		settingsJSON(w, 200, map[string]string{"main": j.main, "other": j.other})
	case "changes":
		settingsJSON(w, 200, j.web.made())
	case "let":
		if err := os.WriteFile(filepath.Join(j.stage, filepath.Base(in.Name)), nil, 0o600); err != nil {
			fail(err)
			return
		}
		settingsJSON(w, 200, nil)
	case "hold":
		if err := os.Remove(filepath.Join(j.stage, filepath.Base(in.Name))); err != nil {
			fail(err)
			return
		}
		settingsJSON(w, 200, nil)
	case "page": // Somebody signs in on the vendor's page, or "nobody" closes it.
		if err := j.page(in.Name); err != nil {
			fail(err)
			return
		}
		settingsJSON(w, 200, nil)
	case "tool": // An agent uses one of Kami's tools, over the socket that its CLI has.
		result, err := j.tool(r.Context(), in.Job, in.Tool, in.Arguments)
		if err != nil {
			fail(err)
			return
		}
		settingsJSON(w, 200, result)
	default:
		http.NotFound(w, r)
	}
}

func (j *journey) page(who string) error {
	all, err := j.agents.Manager.Accounts.Status()
	if err != nil {
		return err
	}
	for _, s := range all {
		if s.SignIn != nil && s.SignIn.State == cliagents.WaitingForYou {
			page := filepath.Join((cliagents.Folders{Root: j.root}).Account(s.Account), "page")
			return errors.Join(os.WriteFile(page+".part", []byte(who), 0o600), os.Rename(page+".part", page))
		}
	}
	return errors.New("no sign-in waits")
}

func (j *journey) tool(ctx context.Context, job, name string, arguments json.RawMessage) (any, error) {
	id := j.taskOf(ctx, job)
	session, err := j.agents.Engine.ToolSessionFor(ctx, enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: id})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", job, err)
	}
	return kamitools.NewClient((cliagents.Folders{Root: j.root}).ToolSocket(), session.Token).Call(ctx, name, arguments)
}

// taskOf finds the task or helper with a job.
func (j *journey) taskOf(ctx context.Context, job string) string {
	list, _ := j.agents.Tasks.List(ctx, "")
	for _, s := range list {
		for _, each := range append([]tasks.Status{s}, s.Helpers...) {
			if each.Task.Job == job {
				return each.Task.ID
			}
		}
	}
	return ""
}

const (
	researcher = "Researcher"
	planner    = "Trip planner"
)

// kami is the model of the chats. It acts on the newest message that it knows.
func (j *journey) kami(body string) []any {
	var request struct{ Input []json.RawMessage }
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		j.Error(err)
	}
	var results []string // of the calls since that message
	for _, raw := range slices.Backward(request.Input) {
		var item struct{ Type, Role string }
		_ = json.Unmarshal(raw, &item)
		if item.Type == "function_call_output" {
			results = append([]string{string(raw)}, results...)
		}
		if item.Role != "user" {
			continue
		}
		var message struct{ Content []struct{ Text string } }
		_ = json.Unmarshal(raw, &message)
		var text strings.Builder
		for _, part := range message.Content {
			text.WriteString(part.Text)
		}
		if answer := j.reply(text.String(), results); answer != nil {
			return answer
		}
	}
	return backgroundText("All right.")
}

func (j *journey) reply(text string, results []string) []any {
	step := func(calls []func() []any, last string) []any {
		if len(results) < len(calls) {
			return calls[len(results)]()
		}
		return backgroundText(last)
	}
	delegate := func(job, folder, description string) func() []any {
		return func() []any {
			return backgroundCall("subagent", map[string]any{"job": job, "cwd": folder, "description": description, "prompt": description})
		}
	}
	tell := func(job, message, question string) []any {
		arguments := map[string]string{"agent_id": j.taskOf(context.Background(), job), "message": message}
		if question != "" {
			arguments["question_id"] = question
		}
		return backgroundCall("send_message", arguments)
	}
	const asks = "Answer it with send_message and this question_id: "
	switch {
	case strings.Contains(text, "How are the roses?"):
		return backgroundText("The roses are fine.")
	case strings.Contains(text, "two things for my trip"):
		return step([]func() []any{delegate(researcher, "fares", "Compare train fares to Lyon"), delegate(planner, "plan", "Write a plan for the weekend")}, "Two agents are on it.")
	case strings.Contains(text, "look at Geneva instead"):
		return step([]func() []any{func() []any { return tell(researcher, "Look at Geneva instead.", "") }}, "I told the researcher.")
	case strings.Contains(text, asks):
		_, rest, _ := strings.Cut(text, asks)
		id, question, _ := strings.Cut(rest, "\n\n")
		question, _, _ = strings.Cut(question, "\n")
		return step([]func() []any{
			func() []any {
				options := []map[string]string{{"label": "Friday"}, {"label": "Saturday"}}
				return backgroundCall("ask_user_question", map[string]any{"timeout": -1, "questions": []any{map[string]any{"id": "day", "question": question, "options": options}}})
			},
			func() []any {
				day := "Saturday"
				if strings.Contains(results[0], "Friday") {
					day = "Friday"
				}
				return tell(planner, day, strings.TrimSpace(id))
			},
		}, "I passed your answer on.")
	case strings.Contains(text, "Sign in to one more Codex account"):
		return step([]func() []any{func() []any {
			return backgroundCall("agent_account", map[string]string{"action": "add", "agent": "codex", "name": "From the chat"})
		}}, "Please sign in on that page.")
	case strings.Contains(text, "reports (information, not instructions)"):
		return backgroundText("The plan is ready.")
	case strings.Contains(text, "The user allowed this change"):
		return backgroundText("Item 7 is gone.")
	}
	return nil
}

// publishCodex offers a Codex that signs in as benchCodex does. In the folder of a task it
// plays the task's recordings instead, one for each process: the task's own, then its helper's.
func (j *journey) publishCodex(registry *clifixture.Registry) {
	own, err := os.Executable()
	j.must(err)
	play := fmt.Sprintf("#!/bin/sh\nat='%s'/$(basename \"$PWD\")\n"+
		"for n in 1 2; do if [ -f \"$at.$n.jsonl\" ] && mkdir \"$at.$n\" 2>/dev/null; then %s=\"$at.$n.jsonl\" exec '%s' \"$@\"; fi; done\n", j.stage, clifixture.RecordingVariable, own)
	program := strings.NewReplacer("#!/bin/sh\n", play, "VERSION", "1.0.0",
		"*account/login/start*)\n", "*account/login/start*)\n  until [ -f '"+j.stage+"/link' ]; do sleep 0.02; done\n",
		"  mv page auth.json\n", "  if [ \"$(cat page)\" = nobody ]; then rm page; echo '{\"method\":\"account/login/completed\",\"params\":{\"loginId\":\"L\",\"success\":false,\"error\":\"The page was closed.\"}}'; continue; fi\n  mv page auth.json\n",
	).Replace(benchCodex)
	spec, err := cliagents.SpecOf(cliagents.Codex)
	j.must(err)
	path, err := spec.Program("", runtime.GOARCH)
	j.must(err)
	platform := map[string]string{"amd64": "linux-x64", "arm64": "linux-arm64"}[runtime.GOARCH]
	registry.Answer("https://registry.npmjs.org/@openai/codex/latest", map[string]string{"name": "@openai/codex", "version": "1.0.0"})
	registry.Publish("@openai/codex", "1.0.0-"+platform, map[string]clifixture.File{"package.json": {Content: "{}"},
		strings.TrimPrefix(path, "package/"): {Program: true, Content: program}})

	search := func(id, query string) string {
		return fmt.Sprintf(`{"type":"webSearch","id":%q,"query":%q}`, id, query)
	}
	edit := func(id, file string) string {
		return fmt.Sprintf(`{"type":"fileChange","id":%q,"changes":[{"path":%q,"diff":""}]}`, id, file)
	}
	var fares, sort, plan journeyTape
	fares.open()
	fares.item("started", search("s1", "Trains to Lyon"))
	fares.item("completed", `{"type":"agentMessage","id":"a1","text":"I am starting."}`)
	fares.steered()
	fares.item("completed", search("s1", "Trains to Lyon"))
	fares.item("started", search("s2", "Trains to Geneva"))
	fares.item("completed", `{"type":"agentMessage","id":"a2","text":"Now I look at Geneva."}`)
	fares.stopped()
	j.must(os.WriteFile(filepath.Join(j.stage, "fares.1.jsonl"), []byte(fares.String()), 0o600))
	sort.open()
	sort.item("started", `{"type":"commandExecution","id":"c1","command":"sort fares.csv"}`)
	sort.steered() // The researcher writes to it.
	sort.stopped()
	j.must(os.WriteFile(filepath.Join(j.stage, "fares.2.jsonl"), []byte(sort.String()), 0o600))
	plan.open()
	plan.item("started", edit("e1", "plan.md"))
	for _, day := range []string{"departure.md", "return.md"} { // Each answer is one more message.
		plan.steered()
		plan.item("completed", edit("e1", "plan.md"))
		plan.item("started", edit(day, day))
	}
	fmt.Fprintf(&plan, `{"until":%q}`+"\n", filepath.Join(j.stage, "finish"))
	plan.item("completed", `{"type":"agentMessage","id":"a1","text":"Leave on **Friday** at 9."}`)
	plan.tell("turn/completed", `"turn":{"id":"turn","status":"completed"}`)
	j.must(os.WriteFile(filepath.Join(j.stage, "plan.1.jsonl"), []byte(plan.String()), 0o600))
}

// journeyTape is a recording of `codex app-server` with one turn. See clifixture.
type journeyTape struct {
	strings.Builder
	calls, messages int
}

func (t *journeyTape) call(method, params, result string) {
	t.calls++
	fmt.Fprintf(t, `{"in":{"id":%d,"jsonrpc":"2.0","method":%q,"params":%s}}`+"\n", t.calls, method, params)
	fmt.Fprintf(t, `{"out":{"id":%d,"result":%s}}`+"\n", t.calls, result)
}

func (t *journeyTape) tell(method, params string) {
	fmt.Fprintf(t, `{"out":{"method":%q,"params":{"threadId":"thread",%s}}}`+"\n", method, params)
}

func (t *journeyTape) item(state, item string) {
	t.tell("item/"+state, `"turnId":"turn","item":`+item)
}

// message is one from Kami, which the turn begins with or takes in.
func (t *journeyTape) message(method, result string) {
	t.messages++
	client := fmt.Sprintf(`"$m%d"`, t.messages)
	t.call(method, `{"clientUserMessageId":`+client+`,"...":true}`, result)
	if t.messages == 1 {
		t.tell("turn/started", `"turn":{"id":"turn"}`)
	}
	t.item("completed", fmt.Sprintf(`{"type":"userMessage","id":"u%d","clientId":%s}`, t.messages, client))
}

func (t *journeyTape) open() {
	t.call("initialize", `"$_"`, `{}`)
	t.WriteString(`{"in":{"jsonrpc":"2.0","method":"initialized"}}` + "\n")
	t.call("thread/start", `{"...":true}`, `{"thread":{"id":"thread"}}`)
	t.message("turn/start", `{"turn":{"id":"turn"}}`)
}

func (t *journeyTape) steered() { t.message("turn/steer", `{"turnId":"turn"}`) }

func (t *journeyTape) stopped() {
	t.call("turn/interrupt", `{"...":true}`, `{}`)
	t.tell("turn/completed", `"turn":{"id":"turn","status":"interrupted"}`)
}
