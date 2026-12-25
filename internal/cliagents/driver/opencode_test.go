package driver_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents/driver"
	"kami/internal/executor"
	"kami/internal/testsupport/clifixture"
)

// recordOpenCodeVariable names the real program. With it the tests here run that program
// against a played model on this computer, in an empty home and with nobody's account, and
// write what both sides say to testdata/opencode. Without it they replay that:
//
//	KAMI_RECORD_OPENCODE=/path/to/opencode go test ./internal/cliagents/driver -run TestOpenCodeTurns
const recordOpenCodeVariable = "KAMI_RECORD_OPENCODE"

// openCodeTalk is a session of the OpenCode driver.
type openCodeTalk struct {
	*talk
	name      string
	home      string
	fault     string
	processes int
	raw       []string // of the processes that were recorded
	model     *openCodeModel
}

func newOpenCodeTalk(t *testing.T, name string, answers ...openCodeReply) *openCodeTalk {
	t.Helper()
	env := clifixture.Environment(t, "none")
	env.Variables = slices.DeleteFunc(env.Variables, func(entry string) bool {
		return strings.HasPrefix(entry, clifixture.RecordingVariable+"=") || strings.HasPrefix(entry, driver.SessionVariable+"=")
	})
	// The name of the folder says nothing about the session, and two of them share an account.
	env.Variables = append(env.Variables, driver.SessionVariable+"=opencode-"+name+"-"+filepath.Base(env.Files), "OPENCODE_SERVER_PASSWORD=secret-"+name, "OPENCODE_DISABLE_AUTOUPDATE=1")
	env.Arguments = []string{"-test.run=^TestOpenCodeProcess$"}
	k := &openCodeTalk{talk: &talk{T: t, env: env}, name: name, home: env.Private, model: &openCodeModel{answers: answers}}
	work := t.TempDir()
	k.options = driver.Options{Workspace: work, Context: "You work for Kami.", Model: "played/played", Process: k.process}
	return k
}

func (k *openCodeTalk) process(context.Context) (driver.Lease, error) {
	k.processes++
	path := filepath.Join("testdata", "opencode", fmt.Sprintf("%s.%d.jsonl", k.name, k.processes))
	role := "replay"
	if os.Getenv(recordOpenCodeVariable) != "" {
		role, path = "record", filepath.Join(k.T.TempDir(), "raw")
		k.raw = append(k.raw, path)
		k.settle()
	}
	path, err := filepath.Abs(path)
	env := k.env
	env.Variables = append(slices.Clone(env.Variables), openCodeRole+"="+role, openCodeFile+"="+path, openCodeProgram+"="+os.Getenv(recordOpenCodeVariable), openCodeFault+"="+k.fault)
	k.fault = ""
	return driver.Lease{Environment: env, Outdated: k.outdated.Load, Done: func() { k.done.Add(1); k.outdated.Store(false) }}, err
}

// settle gives the real program the played model, as an account has its own.
func (k *openCodeTalk) settle() {
	k.Helper()
	folder := filepath.Join(k.home, ".config", "opencode")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		k.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(folder, "opencode.json")); err == nil {
		return
	}
	address := serveModel(k.T, k.model)
	settings, _ := json.Marshal(fields{"providers": fields{"played": fields{"package": "@ai-sdk/openai-compatible", "settings": fields{"baseURL": address + "/v1", "apiKey": "played"},
		"models": fields{"played": fields{"limit": fields{"context": 100000, "output": 10000}}}}}})
	if err := os.WriteFile(filepath.Join(folder, "opencode.json"), settings, 0o600); err != nil {
		k.Fatal(err)
	}
	for name, path := range map[string]string{"CONFIG": ".config", "DATA": ".local/share", "STATE": ".local/state", "CACHE": ".cache"} {
		k.env.Variables = append(k.env.Variables, "XDG_"+name+"_HOME="+filepath.Join(k.home, path))
	}
	// Nothing leaves this computer.
	k.env.Variables = append(k.env.Variables, "SHELL=/bin/sh", "HTTP_PROXY=http://127.0.0.1:9", "HTTPS_PROXY=http://127.0.0.1:9", "NO_PROXY=127.0.0.1,localhost")
}

func (k *openCodeTalk) open() *openCodeTalk { k.Helper(); return k.openFor(time.Hour) }

func (k *openCodeTalk) openFor(rest time.Duration) *openCodeTalk {
	k.Helper()
	ctx, cancel := context.WithTimeout(k.Context(), 30*time.Second)
	defer cancel()
	conn, err := driver.OpenOpenCode(ctx, k.options, rest)
	if err != nil {
		k.Fatal(err)
	}
	k.conn, k.Listener = conn, clifixture.Listen(k.T, conn)
	k.names = append(k.names, conn.SessionID(), "session")
	k.Cleanup(func() { _ = conn.Close() })
	return k
}

// say sends a message with the id that it has in the recording too.
func (k *openCodeTalk) say(text string) driver.Message {
	k.Helper()
	k.messages++
	id := fmt.Sprintf("00000000-0000-4000-8000-%012d", k.messages)
	k.names = append(k.names, id, fmt.Sprintf("m%d", k.messages))
	return k.give(driver.Message{ID: id, Text: text})
}

func (k *openCodeTalk) interrupt() {
	k.Helper()
	if err := k.conn.Interrupt(k.Context()); err != nil {
		k.Fatal(err)
	}
}

func (k *openCodeTalk) ended() driver.Event { k.Helper(); return k.Until(driver.TurnEnded) }

// expect closes the session, compares all events, and keeps the recording.
func (k *openCodeTalk) expect(lines ...string) {
	k.Helper()
	k.compare(k.close(), append(append([]string{"session session"}, lines...), "exited")...)
	k.save()
}

func (k *openCodeTalk) compare(events []driver.Event, lines ...string) {
	k.Helper()
	background := 0
	for at, e := range events {
		events[at].Text = openCodeVaries.ReplaceAllString(e.Text, "$1")
		if e.Kind == driver.TurnStarted && !slices.Contains(k.names, e.TurnID) {
			background++
			k.names = append(k.names, e.TurnID, fmt.Sprintf("own%d", background))
		}
	}
	k.want(slices.DeleteFunc(events, func(e driver.Event) bool { return e.Kind == driver.UsageChanged || e.Kind == driver.Reasoning }), lines...)
}

// openCodeVaries finds what a tool says with names of files and numbers that differ each time.
var openCodeVaries = regexp.MustCompile(`(?s)^(\[no output|Command moved to the background|Created file).*`)

var openCodeKept = regexp.MustCompile(`^(server\.connected|session\.(inbox|execution|text|tool|step|retry)\..*|permission\.asked|form\.created|experimental\.job\.updated)$`)

// save makes recordings of the raw ones, without folders and other things that differ each
// time and that the driver does not read.
func (k *openCodeTalk) save() {
	k.Helper()
	real, _ := filepath.EvalSymlinks(k.options.Workspace)
	home, _ := filepath.EvalSymlinks(k.home)
	rename := strings.NewReplacer(real, "$cwd", k.options.Workspace, "$cwd", home, "/account", k.home, "/account", k.conn.SessionID(), "ses_recorded")
	for index, raw := range k.raw {
		data, err := os.ReadFile(raw)
		if err != nil {
			k.Fatal(err)
		}
		var steps []*openCodeStep
		asked := map[int]*openCodeStep{}
		for line := range strings.Lines(rename.Replace(string(data))) {
			step := &openCodeStep{}
			if err := json.Unmarshal([]byte(line), step); err != nil {
				k.Fatal(err)
			}
			var event struct{ Type string }
			_ = json.Unmarshal(step.Event, &event)
			switch number := step.Number; {
			case step.Event != nil && !openCodeKept.MatchString(event.Type):
			case number == 0:
				steps = append(steps, step)
			case asked[number] == nil:
				asked[number], step.Number = step, 0
				steps = append(steps, step)
			default:
				asked[number].Status, asked[number].Answer = step.Status, step.Answer
			}
		}
		var out strings.Builder
		last := ""
		for _, step := range steps {
			if step.Method != "" && step.Status == 0 {
				continue // The end came before the answer.
			}
			if line, _ := json.Marshal(step); string(line) != last { // It asks again until the tools have started.
				last = string(line)
				out.WriteString(last + "\n")
			}
		}
		path := filepath.Join("testdata", "opencode", fmt.Sprintf("%s.%d.jsonl", k.name, index+1))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			k.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(out.String()), 0o600); err != nil {
			k.Fatal(err)
		}
	}
}

func runs(command string) openCodeReply {
	return openCodeReply{tool: "shell", arguments: fields{"command": command, "description": "Work"}}
}

func TestOpenCodeTurns(t *testing.T) {
	refuses := func(status int, body string) []openCodeReply { return []openCodeReply{{status: status, body: body}} }
	hello := func(k *openCodeTalk) { k.say("Hello."); k.ended() }
	for name, test := range map[string]struct {
		answers []openCodeReply
		prepare func(*openCodeTalk)
		play    func(*openCodeTalk)
		want    []string
	}{
		"plain": {[]openCodeReply{{text: "Hello from the model."}}, nil, hello,
			[]string{"turn.started @m1", "applied m1 @m1", "message Hello from the model. @m1", "turn.ended completed @m1"}},
		"tool": {[]openCodeReply{runs("echo one"), runs("exit 3")}, nil, hello,
			[]string{"turn.started @m1", "applied m1 @m1", "tool.started shell: echo one @m1", "tool.ended shell: one completed @m1",
				"tool.started shell: exit 3 @m1", "tool.ended shell: (no output) failed @m1", "message The work is done. @m1", "turn.ended completed @m1"}},
		"steer": {[]openCodeReply{runs("sleep 1")}, nil, func(k *openCodeTalk) {
			k.say("Run it.")
			k.Until(driver.ToolStarted)
			k.say("Also this.")
			k.say("And this.")
			k.ended()
		}, []string{"turn.started @m1", "applied m1 @m1", "tool.started shell: sleep 1 @m1", "tool.ended shell: (no output, exit code 0) completed @m1",
			"applied m2 @m1", "applied m3 @m1", "message The work is done. @m1", "turn.ended completed @m1"}},
		// The message comes while the model writes its last answer.
		"late": {[]openCodeReply{{text: "One.", delay: time.Second}, {text: "Two."}}, nil, func(k *openCodeTalk) {
			k.say("Run it.")
			k.Until(driver.Applied)
			k.say("Also this.")
			k.Until(driver.Applied)
			k.ended()
		}, []string{"turn.started @m1", "applied m1 @m1", "message One. @m1", "applied m2 @m1", "message Two. @m1", "turn.ended completed @m1"}},
		"interrupt": {[]openCodeReply{runs("sleep 60")}, nil, func(k *openCodeTalk) {
			k.say("Run it.")
			k.Until(driver.ToolStarted)
			k.say("Never mind.")
			k.interrupt()
			k.say("Go on.")
			k.ended()
			k.ended()
		}, []string{"turn.started @m1", "applied m1 @m1", "tool.started shell: sleep 60 @m1", "refused m2 cancelled", "tool.ended shell: [no output cancelled @m1", "turn.ended cancelled @m1",
			"turn.started @m3", "applied m3 @m3", "message The work is done. @m3", "turn.ended completed @m3"}},
		"background": {[]openCodeReply{{tool: "shell", arguments: fields{"command": "sleep 2; echo built", "background": true}}, {text: "It is building."}, {text: "It is built."}}, nil,
			func(k *openCodeTalk) { k.say("Build it."); k.ended(); k.ended() },
			[]string{"turn.started @m1", "applied m1 @m1", "tool.started shell: sleep 2; echo built @m1", "background 1 sleep 2; echo built @m1", "tool.ended shell: Command moved to the background completed @m1",
				"message It is building. @m1", "turn.ended completed @m1", "background 0", "turn.started @own1", "message It is built. @own1", "turn.ended completed @own1"}},
		// The project asks before each edit, and nobody is there to say yes.
		"asks": {[]openCodeReply{{tool: "write", arguments: fields{"path": "made.txt", "content": "x"}}}, func(k *openCodeTalk) {
			settings := `{"agents":{"build":{"permissions":[{"action":"edit","resource":"*","effect":"ask"}]}}}`
			if err := os.WriteFile(filepath.Join(k.options.Workspace, "opencode.json"), []byte(settings), 0o600); err != nil {
				k.Fatal(err)
			}
		}, hello, []string{"turn.started @m1", "applied m1 @m1", "tool.started edit: made.txt @m1", "tool.ended edit: Created file completed @m1", "message The work is done. @m1", "turn.ended completed @m1"}},
		"signed-out": {refuses(401, `{"error":{"message":"bad key"}}`), nil, hello,
			[]string{"turn.started @m1", "applied m1 @m1", "turn.ended failed authentication_required @m1"}},
		"quota": {refuses(429, `{"error":{"message":"You exceeded your current quota","code":"insufficient_quota"}}`), nil, hello,
			[]string{"turn.started @m1", "applied m1 @m1", "turn.ended failed quota_exceeded @m1"}},
		"no-model": {nil, func(k *openCodeTalk) { k.options.Model = "played/other" }, hello,
			[]string{"turn.started @m1", "applied m1 @m1", "turn.ended failed model_unavailable @m1"}},
		"retry": {refuses(500, `{"error":{"message":"overloaded"}}`), nil, hello,
			[]string{"turn.started @m1", "applied m1 @m1", "notice OpenCode tries again: overloaded engine_unavailable @m1", "message The work is done. @m1", "turn.ended completed @m1"}},
		// The stream breaks before the second message is applied, and is back when all is over.
		"cut": {[]openCodeReply{runs("sleep 1")}, func(k *openCodeTalk) { k.fault = "cut" }, func(k *openCodeTalk) {
			k.say("Run it.")
			k.Until(driver.ToolStarted)
			k.say("Also this.")
			k.ended()
			k.say("Go on.")
			k.ended()
		}, []string{"turn.started @m1", "applied m1 @m1", "tool.started shell: sleep 1 @m1", "tool.ended shell: (no output, exit code 0) completed @m1", "applied m2 @m1", "message The work is done. @m1", "turn.ended completed @m1",
			"turn.started @m3", "applied m3 @m3", "message The work is done. @m3", "turn.ended completed @m3"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newOpenCodeTalk(t, name, test.answers...)
			if test.prepare != nil {
				test.prepare(k)
			}
			k.open()
			test.play(k)
			k.expect(test.want...)
			if int(k.done.Load()) != k.processes {
				t.Error("a lease was not given back")
			}
		})
	}
}

func TestOpenCodeGoesOnWithAConversation(t *testing.T) {
	t.Parallel()
	k := newOpenCodeTalk(t, "resume", openCodeReply{text: "Noted."}, openCodeReply{text: "It was seven."}).open()
	k.say("Remember seven.")
	k.ended()
	k.compare(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "message Noted. @m1", "turn.ended completed @m1", "exited")
	k.options.SessionID = k.conn.SessionID()
	k.open()
	turns, err := k.conn.History(t.Context())
	if err != nil || len(turns) != 1 || turns[0].Outcome != driver.Completed || turns[0].Final != "Noted." || turns[0].ID != "00000000-0000-4000-8000-000000000001" ||
		len(turns[0].Messages) != 1 || turns[0].Messages[0] != (driver.HistoryMessage{ID: turns[0].ID, Text: "Remember seven."}) {
		t.Errorf("%+v %v", turns, err)
	}
	k.say("What was it?")
	k.ended()
	k.expect("turn.started @m2", "applied m2 @m2", "message It was seven. @m2", "turn.ended completed @m2")
}

// The server is killed when it has accepted a message for the running turn. The next one
// finds it in the inbox. It is not sent again, and is applied when it is delivered.
func TestOpenCodeIsKilledWithAMessageInItsInbox(t *testing.T) {
	t.Parallel()
	k := newOpenCodeTalk(t, "killed", runs("sleep 60"), openCodeReply{text: "Both are done."})
	k.fault = "killed"
	k.open()
	k.say("Run it.")
	k.Until(driver.ToolStarted)
	second := k.say("Also this.")
	k.compare(k.Rest(), "session session", "turn.started @m1", "applied m1 @m1", "tool.started shell: sleep 60 @m1", "tool.ended shell: cancelled @m1", "turn.ended failed agent_crashed @m1", "exited agent_crashed")
	_ = k.conn.Close()

	k.options.SessionID = k.conn.SessionID()
	k.open()
	turns, err := k.conn.History(t.Context())
	if err != nil || len(turns) != 2 || turns[0].Outcome != "" || len(turns[1].Messages) != 1 || turns[1].Messages[0] != (driver.HistoryMessage{ID: second.ID, Text: second.Text, Queued: true}) {
		t.Errorf("%+v %v", turns, err)
	}
	if err := k.conn.Send(t.Context(), second); err == nil {
		t.Error("the message was sent twice")
	}
	k.ended()
	if turns, err = k.conn.History(t.Context()); err != nil || len(turns) != 1 || len(turns[0].Messages) != 2 || turns[0].Messages[1].Queued || turns[0].Final != "Both are done." {
		t.Errorf("%+v %v", turns, err)
	}
	k.expect("turn.started @m2", "applied m2 @m2", "message Both are done. @m2", "turn.ended completed @m2")
}

// Two sessions run at the same time on one account.
func TestOpenCodeSessionsHaveTheirOwnTools(t *testing.T) {
	t.Parallel()
	asks := openCodeReply{tool: "kami_whoami", arguments: fields{}, delay: time.Second}
	var both [2]*openCodeTalk
	for index := range both {
		name := fmt.Sprintf("tools-%d", index+1)
		k := newOpenCodeTalk(t, name, asks, asks)
		if index == 1 {
			k.home, k.messages = both[0].home, 1 // the account knows each message of all its sessions
			if os.Getenv(recordOpenCodeVariable) != "" {
				k.env.Variables = append(slices.Clone(both[0].env.Variables), driver.SessionVariable+"=second-"+filepath.Base(k.env.Files))
			}
		}
		program, _ := os.Executable()
		k.options.Tools = driver.ToolServer{Command: program, Arguments: []string{"-test.run=^TestOpenCodeProcess$"}, Variables: []string{openCodeRole + "=tools", "KAMI_TOKEN=" + name}}
		both[index] = k.open()
	}
	for _, k := range both {
		k.say("Who are you?")
	}
	for index, k := range both {
		k.ended()
		m := fmt.Sprintf("m%d", index+1)
		k.expect("turn.started @"+m, "applied "+m+" @"+m, "tool.started kami.whoami: {} @"+m, fmt.Sprintf("tool.ended kami.whoami: You are tools-%d completed @%s", index+1, m),
			"message The work is done. @"+m, "turn.ended completed @"+m)
	}
}

func TestOpenCodeRestsAndIsUpdated(t *testing.T) {
	t.Parallel()
	if os.Getenv(recordOpenCodeVariable) != "" {
		t.Skip("it replays the others")
	}
	// The two processes of "resume" follow each other in one session.
	k := newOpenCodeTalk(t, "resume").open()
	k.say("Remember seven.")
	k.ended()
	k.outdated.Store(true)
	k.say("What was it?")
	k.ended()
	k.compare(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "message Noted. @m1", "turn.ended completed @m1",
		"turn.started @m2", "applied m2 @m2", "message It was seven. @m2", "turn.ended completed @m2", "exited")
	if k.processes != 2 || k.done.Load() != 2 {
		t.Errorf("%d processes, and %d ended", k.processes, k.done.Load())
	}

	k = newOpenCodeTalk(t, "plain").openFor(300 * time.Millisecond)
	k.say("Hello.")
	k.ended()
	for end := time.Now().Add(20 * time.Second); k.done.Load() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a server without work goes on")
		}
	}
	k.compare(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "message Hello from the model. @m1", "turn.ended completed @m1", "exited")
}

func TestOpenCodeDoesNotOpenAnUnknownSession(t *testing.T) {
	t.Parallel()
	k := newOpenCodeTalk(t, "missing")
	k.options.SessionID = "ses_missing"
	_, err := driver.OpenCode{}.Open(t.Context(), k.options)
	var failure *enginebridge.Error
	if !errors.As(err, &failure) || failure.Code != driver.SessionMissing {
		t.Fatal(err)
	}
	if os.Getenv(recordOpenCodeVariable) != "" {
		k.conn = sessionNamed{id: "ses_missing_none"}
		k.save()
	}
}

type sessionNamed struct {
	driver.Conn
	id string
}

func (s sessionNamed) SessionID() string { return s.id }

func TestOpenCodeQuota(t *testing.T) {
	t.Parallel()
	none, err := driver.OpenCodeQuotaOf([]byte(`{"location":{"directory":"/"},"data":null}`))
	if err != nil || none.Known || none.Blocked {
		t.Errorf("%+v %v", none, err)
	}
	quota, err := driver.OpenCodeQuotaOf([]byte(`{"data":{"workspace":{"id":"w"},"go":{"rolling":{"percent":100,"limited":true,"resetsAt":1798189199000},
		"weekly":{"percent":40,"limited":false,"resetsAt":1798189199000},"monthly":{"percent":10,"limited":false,"resetsAt":1798189199000}},"budgets":[{"limit":20,"spent":5,"coverage":"all","resetsAt":1798189199000}]}}`))
	if err != nil || !quota.Known || !quota.Blocked || quota.Plan != "OpenCode Go" || len(quota.Windows) != 4 ||
		quota.Windows[0] != (driver.Window{Name: "5h", UsedPercent: 100, ResetsAt: time.Unix(1798189199, 0).UTC()}) || quota.Windows[3].UsedPercent != 25 {
		t.Errorf("%+v %v", quota, err)
	}
}

// started keeps the variables that a CLI is started with.
type started struct {
	clifixture.Unconfined
	variables *[]string
}

func (s started) Program(access executor.Access, variables []string, path string, arguments ...string) (*executor.Program, error) {
	*s.variables = variables
	return s.Unconfined.Program(access, variables, path, arguments...)
}

func TestOpenCodeSettingsAreForOneProcess(t *testing.T) {
	t.Parallel()
	var variables []string
	k := newOpenCodeTalk(t, "tools-1")
	k.env.Programs = started{variables: &variables}
	k.env.Variables = append(k.env.Variables, "OPENCODE_CONFIG_CONTENT={}")
	k.options.Tools = driver.ToolServer{Command: "/bin/kami", Arguments: []string{"mcp"}, Variables: []string{"KAMI_TOKEN=a=b"}}
	if os.Getenv(recordOpenCodeVariable) != "" {
		t.Skip("it replays another one")
	}
	k.open()
	content := slices.DeleteFunc(variables, func(entry string) bool { return !strings.HasPrefix(entry, "OPENCODE_CONFIG_CONTENT=") })
	if len(content) != 1 {
		t.Fatal(content)
	}
	var settings struct {
		Instructions []string
		Permissions  []struct{ Action, Resource, Effect string }
		MCP          struct {
			Servers map[string]struct {
				Command     []string
				Environment map[string]string
			}
		}
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(content[0], "OPENCODE_CONFIG_CONTENT=")), &settings); err != nil {
		t.Fatal(err)
	}
	tools := settings.MCP.Servers["kami"]
	if !slices.Equal(tools.Command, []string{"/bin/kami", "mcp"}) || tools.Environment["KAMI_TOKEN"] != "a=b" {
		t.Errorf("%+v", tools)
	}
	if len(settings.Permissions) != 2 || settings.Permissions[0].Effect != "allow" || settings.Permissions[1].Action != "question" || settings.Permissions[1].Effect != "deny" {
		t.Errorf("%+v", settings.Permissions)
	}
	if data, err := os.ReadFile(settings.Instructions[0]); err != nil || string(data) != k.options.Context {
		t.Errorf("%q %v", data, err)
	}
}
