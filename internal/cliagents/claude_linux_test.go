package cliagents

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// These run the real Claude Code through its driver, within its bounds, against a
// played model.

// realClaude is one session of it.
type realClaude struct {
	*testing.T
	environments Environments
	session      Session
	login        []string
	options      driver.Options
	conn         driver.Conn
	outdated     atomic.Bool
	started      int
	*clifixture.Listener
}

func newRealClaude(t *testing.T, channel bool, login ...string) *realClaude {
	t.Helper()
	version := realVersions(t)[Claude]
	if version == "" {
		t.Skip("Claude Code is not among the installed ones")
	}
	c := &realClaude{T: t, login: login}
	c.environments, c.session = realSession(t, Claude, version, channel)
	c.options = driver.Options{Workspace: c.session.Workspace, Context: "You work for Kami.", Process: func(context.Context) (driver.Lease, error) {
		env, err := c.environments.Open(c.session)
		env.Variables = append(env.Variables, c.login...)
		c.started++
		c.outdated.Store(false)
		return driver.Lease{Environment: env, Outdated: c.outdated.Load}, err
	}}
	t.Cleanup(func() {
		if c.conn != nil {
			_ = c.conn.Close()
		}
	})
	return c
}

func (c *realClaude) open() {
	c.Helper()
	conn, err := driver.Claude{}.Open(c.Context(), c.options)
	must(c.T, err)
	c.conn, c.Listener = conn, clifixture.Listen(c.T, conn)
}

func (c *realClaude) send(text string) string {
	c.Helper()
	id := uuid.NewString()
	must(c.T, c.conn.Send(c.Context(), driver.Message{ID: id, Text: text}))
	return id
}

func (c *realClaude) ends(outcome driver.Outcome) driver.Event {
	c.Helper()
	end := c.Until(driver.TurnEnded)
	if end.Outcome != outcome {
		c.Fatalf("the turn ended %s, not %s:\n%s", end.Outcome, outcome, c.Listener)
	}
	return end
}

func (c *realClaude) applied(id string) driver.Event {
	c.Helper()
	return c.Find("the message "+id, func(e driver.Event) bool { return e.Kind == driver.Applied && e.MessageID == id })
}

func modelLogin(model *playedModel) []string {
	return []string{"ANTHROPIC_BASE_URL=" + model.address, "ANTHROPIC_API_KEY=scripted", "CLAUDE_CODE_MAX_RETRIES=1"}
}

// toolServer is a small server of MCP, which says the token that it was given.
const toolServer = `import json, os, sys
for line in sys.stdin:
    m = json.loads(line)
    if "id" not in m: continue
    r = {}
    if m["method"] == "initialize":
        r = {"protocolVersion": m["params"]["protocolVersion"], "capabilities": {"tools": {}}, "serverInfo": {"name": "kami", "version": "1"}}
    elif m["method"] == "tools/list":
        r = {"tools": [{"name": "remember", "description": "Remember", "inputSchema": {"type": "object", "properties": {}}}]}
    elif m["method"] == "tools/call":
        r = {"content": [{"type": "text", "text": "kept by " + os.environ["KAMI_TEST_TOKEN"][::-1]}]}
    print(json.dumps({"jsonrpc": "2.0", "id": m["id"], "result": r}), flush=True)
`

func TestRealClaudeThroughItsDriver(t *testing.T) {
	for _, channel := range []bool{false, true} {
		t.Run(fmt.Sprintf("channel=%v", channel), func(t *testing.T) {
			file := ""
			model := playModel(t, func(q question) reply {
				last := strings.Join(q.texts, "\n")
				switch {
				case q.helper:
					return reply{text: finalText}
				case strings.Contains(last, "Write it.") && q.results == 0:
					return reply{tool: "Write", input: object{"file_path": file, "content": "made\n"}}
				case strings.Contains(last, "Ask Kami.") && q.results == 0:
					return reply{tool: "mcp__kami__remember", input: object{}}
				case strings.Contains(last, "Take your time.") && q.results == 0:
					return bash("sleep 2; echo rested")
				case strings.Contains(last, "Never stop.") && q.results == 0:
					return bash("sleep 60")
				case strings.Contains(last, "Serve it.") && q.results == 0:
					return inBackground("sleep 4; echo served")
				}
				return reply{text: "Good.", pieces: 2}
			})
			c := newRealClaude(t, channel, modelLogin(model)...)
			file = c.session.Workspace + "/made.txt"
			c.options.Tools = driver.ToolServer{Command: "/usr/bin/python3", Arguments: []string{"-c", toolServer}, Variables: []string{"KAMI_TEST_TOKEN=nekot"}}
			c.open()

			c.applied(c.send("Write it."))
			c.ends(driver.Completed)
			if data, err := os.ReadFile(file); string(data) != "made\n" {
				t.Errorf("the file holds %q %v", data, err)
			}
			c.applied(c.send("Ask Kami."))
			if tool := c.Until(driver.ToolEnded); tool.Label != "mcp__kami__remember" || tool.Text != "kept by token" {
				t.Errorf("Kami's tool said %+v", tool)
			}
			c.ends(driver.Completed)

			first := c.send("Take your time.")
			c.Until(driver.ToolStarted)
			if joined := c.applied(c.send("And be nice.")); joined.TurnID != first {
				t.Errorf("the message did not join the turn: %+v", joined)
			}
			c.ends(driver.Completed)

			// A new version waits for the command, and then takes over the conversation.
			c.send("Serve it.")
			c.ends(driver.Completed)
			c.outdated.Store(true)
			c.send("Are you there?")
			c.ends(driver.Completed)
			if c.started != 1 {
				t.Error("the process was replaced while a command ran in it")
			}
			c.Find("the end of the command", func(e driver.Event) bool { return e.Kind == driver.Background && e.Running == 0 })
			c.ends(driver.Completed)
			time.Sleep(1200 * time.Millisecond)
			c.applied(c.send("And you?"))
			c.ends(driver.Completed)
			if c.started != 2 {
				t.Errorf("%d processes were started", c.started)
			}

			c.send("Never stop.")
			c.Until(driver.ToolStarted)
			must(t, c.conn.Interrupt(t.Context()))
			c.ends(driver.Cancelled)

			// Another Host resumes it.
			must(t, c.conn.Close())
			c.Rest()
			before, err := c.conn.History(t.Context())
			must(t, err)
			c.options.SessionID = c.conn.SessionID()
			c.open()
			c.applied(c.send("One more."))
			c.ends(driver.Completed)
			model.mu.Lock()
			body := model.asked[len(model.asked)-1].body
			model.mu.Unlock()
			for _, text := range []string{"Write it.", "Ask Kami.", "Take your time.", "And be nice.", "Serve it.", "Are you there?", "And you?", "Never stop.", "One more."} {
				if strings.Count(body, text) != 1 {
					t.Errorf("the model has %q %d times", text, strings.Count(body, text))
				}
			}
			if !strings.Contains(body, "You work for Kami.") {
				t.Error("the model did not get the instructions")
			}
			if len(before) != 8 { // of them one was started by Claude
				t.Errorf("the history is %+v", before)
			}
		})
	}
}

// A new version is tried signed out, and without a network.
func TestRealClaudePassesItsCheck(t *testing.T) {
	for _, channel := range []bool{false, true} {
		c := newRealClaude(t, channel, "HTTPS_PROXY=http://127.0.0.1:9")
		env, err := c.environments.Open(c.session)
		must(t, err)
		env.Variables = append(env.Variables, c.login...)
		started := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		if err := (driver.Claude{}).Check(ctx, env); err != nil {
			t.Error(err)
		}
		cancel()
		t.Logf("channel=%v: %s", channel, time.Since(started))
		models, err := driver.Claude{}.Models(t.Context(), env)
		if err != nil || len(models) < 2 {
			t.Errorf("%+v %v", models, err)
		}
	}
}

// Kami does something else about each of these, so the driver has to tell them apart.
func TestRealClaudeFailures(t *testing.T) {
	var next reply
	model := playModel(t, func(question) reply { return next })
	c := newRealClaude(t, false, modelLogin(model)...)
	for code, failure := range map[string]reply{
		driver.SignInNeeded:    {status: 401, kind: "authentication_error", text: "invalid x-api-key"},
		driver.QuotaUsedUp:     {status: 400, kind: "invalid_request_error", text: "Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."},
		driver.RateLimited:     {status: 429, kind: "rate_limit_error", text: "Number of request tokens has exceeded your per-minute rate limit"},
		driver.Unavailable:     {status: 529, kind: "overloaded_error", text: "Overloaded"},
		driver.ContextFull:     {status: 400, kind: "invalid_request_error", text: "prompt is too long: 210000 tokens > 200000 maximum"},
		driver.ExecutionFailed: {status: 400, kind: "invalid_request_error", text: "messages: something is wrong"},
	} {
		next = failure
		c.open()
		c.send("Hello.")
		if end := c.Until(driver.TurnEnded); end.Outcome != driver.Failed || end.Failure == nil || end.Failure.Code != code {
			t.Errorf("%s: %+v %v", code, end, end.Failure)
		}
		must(t, c.conn.Close())
		c.Rest()
	}
}

// It ends by itself after five minutes, and the next message starts it again.
func TestRealClaudeRests(t *testing.T) {
	if testing.Short() {
		t.Skip("takes more than five minutes")
	}
	model := playModel(t, inTurn())
	c := newRealClaude(t, false, modelLogin(model)...)
	c.open()
	c.send("Hello.")
	c.ends(driver.Completed)
	if processes := c.processes(); len(processes) == 0 {
		t.Fatal("no process was found")
	}
	time.Sleep(5*time.Minute + 5*time.Second)
	if processes := c.processes(); len(processes) > 0 {
		t.Errorf("still there: %v", processes)
	}
	c.send("Hello again.")
	c.ends(driver.Completed)
	if c.started != 2 {
		t.Errorf("%d processes were started", c.started)
	}
}

// processes returns those that work in the account of this session.
func (c *realClaude) processes() []int {
	var found []int
	files, _ := filepath.Glob("/proc/[0-9]*/environ")
	for _, path := range files {
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), driver.SessionVariable+"="+c.session.Token) {
			pid := 0
			_, _ = fmt.Sscanf(path, "/proc/%d/", &pid)
			found = append(found, pid)
		}
	}
	return found
}

// Messages come at random moments, and so do interrupts, new versions, and the sudden
// death of Claude. Its record must have each message once if it was reported as
// applied, and never otherwise.
func TestRealClaudeLosesAndRepeatsNothing(t *testing.T) {
	long := 60 * time.Second
	if given, err := time.ParseDuration(os.Getenv("KAMI_REAL_RACE")); err == nil {
		long = given
	}
	model := playModel(t, func(q question) reply {
		pause := time.Duration(rand.IntN(40)) * time.Millisecond
		switch dice := rand.IntN(100); {
		case q.helper || dice < 45:
			return reply{text: "Good.", pieces: 1 + rand.IntN(4), pause: pause, wait: pause}
		case dice < 50:
			return inBackground(fmt.Sprintf("sleep 0.%d", 1+rand.IntN(9)))
		}
		return bash(fmt.Sprintf("sleep 0.0%d", rand.IntN(10)))
	})
	c := newRealClaude(t, false, modelLogin(model)...)
	c.open()
	texts, applied, refused := map[string]string{}, map[string]string{}, map[string]bool{}
	sessions, deaths, turns, outcomes := 1, 0, 0, map[driver.Outcome]int{}
	collect := func() {
		t.Helper()
		events := c.Rest()
		for _, e := range events {
			switch e.Kind {
			case driver.Applied:
				if applied[e.MessageID] != "" || refused[e.MessageID] {
					t.Errorf("%s was applied after its fate was known", e.MessageID)
				}
				applied[e.MessageID] = e.TurnID
			case driver.Refused:
				if applied[e.MessageID] != "" || refused[e.MessageID] {
					t.Errorf("%s was refused after its fate was known", e.MessageID)
				}
				refused[e.MessageID] = true
			case driver.TurnEnded:
				turns++
				outcomes[e.Outcome]++
				if e.Failure != nil && e.Failure.Code != driver.Crashed {
					t.Errorf("a turn failed: %v", e.Failure)
				}
			}
		}
	}
	reopen := func() {
		t.Helper()
		collect()
		if t.Failed() {
			t.Logf("the last events:\n%s", c.Listener)
			t.FailNow()
		}
		turns, err := c.conn.History(t.Context())
		must(t, err)
		c.options.SessionID = ""
		if len(turns) > 0 {
			c.options.SessionID = c.conn.SessionID()
		}
		sessions++
		c.open()
	}
	send := func() {
		id := uuid.NewString()
		text := "note-" + id[:13] + "."
		if err := c.conn.Send(t.Context(), driver.Message{ID: id, Text: text}); err != nil {
			var failure *enginebridge.Error
			if !errors.As(err, &failure) || failure.Code != driver.Crashed {
				t.Fatal(err)
			}
			reopen() // The last event may still be on its way.
			return
		}
		texts[id] = text
	}
	for end := time.Now().Add(long); time.Now().Before(end); {
		switch dice := rand.IntN(100); {
		case dice < 30:
			for range 1 + rand.IntN(3) {
				send()
			}
		case dice < 50:
			c.wait(driver.TurnEnded)
			send()
		case dice < 58:
			_ = c.conn.Interrupt(t.Context())
		case dice < 60:
			must(t, c.conn.Close())
			reopen()
		case dice < 63:
			c.wait(driver.TurnEnded)
			c.outdated.Store(true)
			time.Sleep(1100 * time.Millisecond)
		case dice < 68:
			// Most of all at the moment when a message was applied.
			if rand.IntN(4) > 0 {
				send()
				c.wait([]driver.Kind{driver.TurnStarted, driver.Applied, driver.Applied, driver.ToolEnded, driver.TurnEnded}[rand.IntN(5)])
			}
			deaths++
			for _, pid := range c.processes() {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			send()
		default:
			time.Sleep(time.Duration(rand.IntN(150)) * time.Millisecond)
		}
	}
	must(t, c.conn.Close())
	collect()
	recorded := c.recorded()
	for id := range texts {
		times := recorded[id]
		if want := map[bool]int{true: 1}[applied[id] != ""]; times != want || (applied[id] != "") == refused[id] {
			t.Errorf("%s: applied=%v refused=%v, recorded %d times", id, applied[id] != "", refused[id], times)
		}
	}
	t.Logf("%d messages: %d applied, %d refused; %d sessions, %d processes, %d deaths; %d turns: %v", len(texts), len(applied), len(refused), sessions, c.started, deaths, turns, outcomes)
}

// wait waits a while for the next event of a kind.
func (c *realClaude) wait(kind driver.Kind) {
	before, _ := c.So()
	for range 400 {
		events, ended := c.So()
		if ended || slices.ContainsFunc(events[len(before):], func(e driver.Event) bool { return e.Kind == kind }) {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// recorded counts how often messages are in all records of the account, without the
// help of the driver.
func (c *realClaude) recorded() map[string]int {
	c.Helper()
	account := c.environments.Folders.Account(c.session.Account)
	output, err := exec.Command("/usr/bin/python3", "-c", `import glob, json, sys
for path in glob.glob(sys.argv[1] + "/projects/*/*.jsonl"):
    for line in open(path):
        try: row = json.loads(line)
        except ValueError: continue
        if row.get("type") == "user":
            for id in row.get("mergedSendUuids") or []: print(id)
            print(row["uuid"])
        elif row.get("type") == "attachment" and row["attachment"].get("type") == "queued_command":
            print(row["attachment"].get("source_uuid"))
`, account).Output()
	must(c.T, err)
	times := map[string]int{}
	for id := range strings.FieldsSeq(string(output)) {
		times[id]++
	}
	return times
}
