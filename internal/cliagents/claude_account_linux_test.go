package cliagents

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/cliagents/driver"
	"kami/internal/executor"
)

// accountVariable is set to "claude" to try Claude Code with somebody's own account. The
// test installs the current version, asks for a sign-in, and has it do three short turns.
// The account's folder is removed at the end, and so is the container. From the top of the
// repository:
//
//	GOOS=linux GOARCH=$(go env GOARCH) CGO_ENABLED=0 go test -c -o ~/.kami-try.test ./internal/cliagents && docker run --rm -it \
//	  -v ~/.kami-try.test:/try:ro -e KAMI_REAL_ACCOUNT=claude --entrypoint /try kami/host-verify:dev -test.v -test.run TestClaudeWithARealAccount; rm ~/.kami-try.test
const accountVariable = "KAMI_REAL_ACCOUNT"

func TestClaudeWithARealAccount(t *testing.T) {
	if os.Getenv(accountVariable) != string(Claude) {
		t.Skip("set " + accountVariable + "=claude at a terminal, to sign in")
	}
	builder, err := executor.NewVerifiedBuilder("container")
	must(t, err)
	folders := Folders{hostData}
	store, err := OpenStore(folders.State())
	must(t, err)
	installs, err := OpenInstalls(t.Context(), InstallOptions{Folders: folders, Store: store, Programs: builder, Tell: func(e Event) { fmt.Printf("%+v\n", e) }})
	must(t, err)
	defer installs.Close()
	fmt.Println("Installing Claude Code …")
	version, err := installs.Install(t.Context(), Claude)
	must(t, err)

	c := &realClaude{T: t}
	c.environments, c.session = realSession(t, Claude, version, false)
	c.options = driver.Options{Workspace: c.session.Workspace, Effort: "low", Context: "You work for Kami. This is a short trial.", Process: func(context.Context) (driver.Lease, error) {
		use, err := installs.Use(Claude)
		if err != nil {
			return driver.Lease{}, err
		}
		session := c.session
		session.Version = use.Version
		env, err := c.environments.Open(session)
		if err != nil {
			use.Done()
			return driver.Lease{}, err
		}
		return driver.Lease{Environment: env, Outdated: use.Outdated, Done: use.Done}, nil
	}}
	t.Cleanup(func() {
		if c.conn != nil {
			_ = c.conn.Close()
		}
	})
	c.signIn()
	c.threeTurns()

	lease, err := c.options.Process(t.Context())
	must(t, err)
	defer lease.Done()
	models, err := driver.Claude{}.Models(t.Context(), lease.Environment)
	must(t, err)
	quota, err := driver.Claude{}.Quota(t.Context(), lease.Environment)
	must(t, err)
	fmt.Printf("%d models; known quota: %v, %d windows\n", len(models), quota.Known, len(quota.Windows))
	fmt.Print(c.Listener)
}

// signIn has the program itself ask for the sign-in, within its bounds.
func (c *realClaude) signIn() {
	c.Helper()
	lease, err := c.options.Process(c.Context())
	must(c.T, err)
	defer lease.Done()
	env := lease.Environment
	program, err := env.Programs.Program(env.Access, env.Variables, env.Binary, append(env.Arguments, "auth", "login")...)
	must(c.T, err)
	program.Dir = env.Files
	program.Stdin, program.Stdout, program.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := program.Run(); err != nil {
		c.Fatalf("nobody signed in: %v", err)
	}
}

// threeTurns has it edit a file, take a message during a turn, and go on after a restart.
func (c *realClaude) threeTurns() {
	c.Helper()
	c.open()
	c.applied(c.send("Create the file made.txt in your current folder. It holds only the word kami. Then say done."))
	c.ends(driver.Completed)
	if data, err := os.ReadFile(c.session.Workspace + "/made.txt"); strings.TrimSpace(string(data)) != "kami" {
		c.Errorf("the file holds %q %v", data, err)
	}

	first := c.send("Run this command in the foreground, once, and then say in one sentence that it has ended: sleep 15; echo rested")
	c.Until(driver.ToolStarted)
	id := uuid.NewString()
	must(c.T, c.conn.Steer(c.Context(), driver.Message{ID: id, Text: "Also put the word purple in that sentence."}))
	if joined := c.applied(id); joined.TurnID != first {
		c.Errorf("the message did not join the turn: %+v", joined)
	}
	c.says("purple")

	must(c.T, c.conn.Close())
	c.Rest()
	fmt.Print(c.Listener)
	c.options.SessionID = c.conn.SessionID()
	c.open()
	c.applied(c.send("Which colour did I ask you to put in your sentence? Answer with one word."))
	c.says("purple")
}

// says wants a word in the last message of the turn.
func (c *realClaude) says(word string) {
	c.Helper()
	c.ends(driver.Completed)
	events, _ := c.So()
	last := ""
	for _, e := range events {
		if e.Kind == driver.Said {
			last = e.Text
		}
	}
	if !strings.Contains(strings.ToLower(last), word) {
		c.Errorf("it said %q, without %s", last, word)
	}
}

// The three turns must work before anybody signs in for them.
func TestTheTrialWithoutAnAccount(t *testing.T) {
	file := ""
	model := playModel(t, func(q question) reply {
		last := strings.Join(q.texts, "\n")
		switch {
		case strings.Contains(last, "made.txt") && q.results == 0:
			return reply{tool: "Write", input: object{"file_path": file, "content": "kami\n"}, wait: 300 * time.Millisecond}
		case strings.Contains(last, "sleep 15") && q.results == 0:
			return bash("sleep 3; echo rested")
		}
		return reply{text: "Purple.", wait: 300 * time.Millisecond}
	})
	c := newRealClaude(t, false, modelLogin(model)...)
	file = c.session.Workspace + "/made.txt"
	c.options.Effort = "low"
	c.threeTurns()
}
