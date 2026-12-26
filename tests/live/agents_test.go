// Package live tries Kami's code against real services, with the accounts of whoever runs
// it. Nothing here runs unless it is asked for.
package live

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/executor"
	"kami/internal/testsupport/clifixture"
)

// TestAgents works with each CLI that is on PATH, on the account that it is signed in to.
// It uses some of that account's quota, and of an API key's money:
//
//	RUN_LIVE_AGENTS=1 go test ./tests/live -run Agents -v
//
// KAMI_LIVE_AGENTS=codex,claude tries only those, and then each of them has to be there.
func TestAgents(t *testing.T) {
	if os.Getenv("RUN_LIVE_AGENTS") != "1" {
		t.Skip("set RUN_LIVE_AGENTS=1; it uses the accounts of the CLIs on this computer")
	}
	var wanted []string
	if names := os.Getenv("KAMI_LIVE_AGENTS"); names != "" {
		wanted = strings.Split(names, ",")
		for _, name := range wanted {
			if _, err := cliagents.SpecOf(cliagents.CLI(name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, spec := range cliagents.Specs() {
		if wanted != nil && !slices.Contains(wanted, string(spec.ID)) {
			continue
		}
		t.Run(string(spec.ID), func(t *testing.T) {
			t.Parallel()
			program, err := exec.LookPath(string(spec.ID))
			if err != nil {
				if wanted != nil {
					t.Fatal(err)
				}
				t.Skip(spec.Name + " is not installed")
			}
			(&agent{T: t, cli: string(spec.ID), env: ownAccount(t, spec, program)}).steps()
		})
	}
}

// ownAccount is the CLI as its owner runs it in a shell, without Kami's sandbox and folders.
func ownAccount(t *testing.T, spec cliagents.Spec, program string) driver.Environment {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	private := home // where agy has its folder
	switch spec.ID {
	case cliagents.Codex:
		private = filepath.Join(home, ".codex")
	case cliagents.Claude:
		private = filepath.Join(home, ".claude")
	}
	if folder := os.Getenv(spec.Private); spec.Private != "" && folder != "" {
		private = folder
	}
	// Kami can be what runs this test. Its session and password are not those that are tried.
	variables := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, driver.SessionVariable+"=") || strings.HasPrefix(entry, "OPENCODE_SERVER_PASSWORD=")
	})
	variables = append(variables, driver.SessionVariable+"=live-"+rand.Text())
	switch spec.ID {
	case cliagents.Claude:
		// Claude Code can be what runs this test. Its session is not the one that is tried.
		variables = slices.DeleteFunc(variables, func(entry string) bool {
			return strings.HasPrefix(entry, "CLAUDECODE=") || strings.HasPrefix(entry, "CLAUDE_CODE_ENTRYPOINT=")
		})
	case cliagents.OpenCode:
		variables = append(variables, "OPENCODE_SERVER_PASSWORD="+rand.Text())
	}
	for _, entry := range spec.Variables {
		if entry != "IS_SANDBOX=1" || os.Geteuid() == 0 {
			variables = append(variables, entry)
		}
	}
	return driver.Environment{Binary: program, Variables: variables, Private: private, Files: t.TempDir(), Tools: t.TempDir(), Programs: clifixture.Unconfined{}}
}

// The shell of whoever runs the trial can hold the session and password of another one.
func TestOwnAccountReplacesAnInheritedSession(t *testing.T) {
	const password = "OPENCODE_SERVER_PASSWORD"
	t.Setenv(driver.SessionVariable, "inherited")
	t.Setenv(password, "inherited")
	for _, spec := range cliagents.Specs() {
		wanted := map[string]int{driver.SessionVariable: 1, password: 0}
		if spec.ID == cliagents.OpenCode {
			wanted[password] = 1
		}
		env := ownAccount(t, spec, "unused")
		for name, count := range wanted {
			var values []string
			for _, entry := range env.Variables {
				if value, found := strings.CutPrefix(entry, name+"="); found {
					values = append(values, value)
				}
			}
			if len(values) != count || slices.Contains(values, "inherited") {
				t.Errorf("%s has %s = %q, not %d new", spec.ID, name, values, count)
			}
		}
	}
}

// agent is one CLI on trial.
type agent struct {
	*testing.T
	cli     string
	env     driver.Environment
	conn    driver.Conn
	pending []driver.Event // read, but not yet asked for

	mu      sync.Mutex
	started []*executor.Program
}

// Program keeps what the driver starts, so that a step can kill it.
func (a *agent) Program(access executor.Access, environment []string, path string, arguments ...string) (*executor.Program, error) {
	program, err := a.env.Programs.Program(access, environment, path, arguments...)
	if err == nil {
		a.mu.Lock()
		a.started = append(a.started, program)
		a.mu.Unlock()
	}
	return program, err
}

// step gives one step its own time. A failure begins with the name of the step.
func (a *agent) step(name string, limit time.Duration, work func(context.Context) error) {
	a.Helper()
	ctx, cancel := context.WithTimeout(a.Context(), limit)
	defer cancel()
	begun := time.Now()
	err := work(ctx)
	if err != nil {
		a.Fatalf("%s, step %q, after %s: %v", a.cli, name, time.Since(begun).Round(time.Millisecond), err)
	}
	a.Logf("%s: %s took %s", a.cli, name, time.Since(begun).Round(time.Millisecond))
}

func (a *agent) steps() {
	cli, err := driver.Of(a.cli)
	if err != nil {
		a.Fatal(err)
	}
	work, watched := a.TempDir(), a.env
	watched.Programs = a
	options := driver.Options{Workspace: work, Context: "This is a short trial of you. Do exactly what you are asked, and nothing else.",
		Process: func(context.Context) (driver.Lease, error) { return driver.Lease{Environment: watched}, nil }}
	open := func(ctx context.Context) error {
		conn, err := cli.Open(ctx, options)
		if err != nil {
			return err // The connection before this one still names the conversation to remove.
		}
		a.conn, a.pending = conn, nil
		return nil
	}
	a.Cleanup(func() {
		if a.conn == nil {
			return
		}
		id := a.conn.SessionID()
		_ = a.conn.Close()
		for range a.conn.Events() {
		}
		// The trial does not stay among the owner's conversations.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := driver.Forget(ctx, a.cli, a.env, id); err != nil {
			a.Logf("%s: the conversation %s is still there: %v", a.cli, id, err)
		}
	})

	a.step("models", time.Minute, func(ctx context.Context) error {
		models, err := cli.Models(ctx, a.env)
		if err == nil && len(models) == 0 {
			err = errors.New("it named no models")
		}
		return err
	})
	a.step("quota", time.Minute, func(ctx context.Context) error {
		quota, err := cli.Quota(ctx, a.env)
		if err == nil && quota.Blocked {
			err = errors.New("the account has nothing left, so the other steps cannot work")
		}
		a.Logf("%s: known quota: %v, %d windows", a.cli, quota.Known, len(quota.Windows))
		return err
	})
	a.step("start", time.Minute, open)
	a.step("turn", 2*time.Minute, func(ctx context.Context) error {
		if _, err := a.send(ctx, "Remember the word heron. Answer with that word only."); err != nil {
			return err
		}
		return a.answers(ctx, "heron")
	})
	a.step("steer", 3*time.Minute, func(ctx context.Context) error {
		if _, err := a.send(ctx, "Run this command once, in the foreground: sleep 15; echo rested\nThen say in one sentence that it has ended."); err != nil {
			return err
		}
		if err := a.working(ctx); err != nil {
			return err
		}
		id := uuid.NewString()
		if err := a.conn.Steer(ctx, driver.Message{ID: id, Text: "Also put the word purple in that sentence."}); err != nil {
			return err
		}
		if err := a.applied(ctx, id); err != nil {
			return err
		}
		return a.answers(ctx, "purple")
	})
	a.step("interrupt", 2*time.Minute, func(ctx context.Context) error {
		if _, err := a.send(ctx, "Run this command once, in the foreground: sleep 100"); err != nil {
			return err
		}
		if err := a.working(ctx); err != nil {
			return err
		}
		if err := a.conn.Interrupt(ctx); err != nil {
			return err
		}
		end, _, err := a.ends(ctx)
		if err == nil && end.Outcome != driver.Cancelled {
			err = fmt.Errorf("the turn ended %s", end.Outcome)
		}
		return err
	})
	a.step("resume after the process was killed", 3*time.Minute, func(ctx context.Context) error {
		// While it works: a driver replaces one that dies with nothing to do and says nothing.
		if _, err := a.send(ctx, "Run this command once, in the foreground: sleep 30"); err != nil {
			return err
		}
		if err := a.working(ctx); err != nil {
			return err
		}
		if err := a.kill(ctx); err != nil {
			return err
		}
		options.SessionID = a.conn.SessionID()
		_ = a.conn.Close()
		if err := open(ctx); err != nil {
			return err
		}
		turns, err := a.conn.History(ctx)
		if err != nil {
			return err
		}
		if len(turns) < 3 {
			return fmt.Errorf("its record has %d turns, without the 3 that had ended", len(turns))
		}
		if _, err := a.send(ctx, "Which word did I ask you to remember first? Answer with that word only."); err != nil {
			return err
		}
		return a.answers(ctx, "heron")
	})
}

// send begins a turn, and returns when the message is in the conversation.
func (a *agent) send(ctx context.Context, text string) (string, error) {
	id := uuid.NewString()
	if err := a.conn.Send(ctx, driver.Message{ID: id, Text: text}); err != nil {
		return id, err
	}
	return id, a.applied(ctx, id)
}

// next reads events until one is wanted, and keeps the others for whoever asks next.
func (a *agent) next(ctx context.Context, what string, wanted func(driver.Event) bool) (driver.Event, error) {
	for index, e := range a.pending {
		if wanted(e) {
			a.pending = slices.Delete(a.pending, index, index+1)
			return e, nil
		}
	}
	for {
		select {
		case e, more := <-a.conn.Events():
			switch {
			case !more:
				return e, fmt.Errorf("the events ended before %s:\n%s", what, clifixture.Describe(a.pending))
			case wanted(e):
				return e, nil
			case e.Kind != driver.Text && e.Kind != driver.Reasoning:
				a.pending = append(a.pending, e)
			}
		case <-ctx.Done():
			return driver.Event{}, fmt.Errorf("waited for %s: %w\n%s", what, ctx.Err(), clifixture.Describe(a.pending))
		}
	}
}

func (a *agent) applied(ctx context.Context, id string) error {
	e, err := a.next(ctx, "the message in the conversation", func(e driver.Event) bool {
		return e.MessageID == id && (e.Kind == driver.Applied || e.Kind == driver.Refused)
	})
	if err == nil && e.Kind == driver.Refused {
		return fmt.Errorf("the message was refused: %s", clifixture.Describe([]driver.Event{e}))
	}
	return err
}

// working waits for the command of a turn, which must not end before it.
func (a *agent) working(ctx context.Context) error {
	e, err := a.next(ctx, "a command", func(e driver.Event) bool { return e.Kind == driver.ToolStarted || e.Kind == driver.TurnEnded })
	if err == nil && e.Kind == driver.TurnEnded {
		return fmt.Errorf("the turn ended %s without a command", e.Outcome)
	}
	return err
}

// ends waits for the end of the turn, and returns what the CLI said last in it.
func (a *agent) ends(ctx context.Context) (end driver.Event, said string, err error) {
	end, err = a.next(ctx, "the end of the turn", func(e driver.Event) bool { return e.Kind == driver.TurnEnded })
	for _, e := range a.pending {
		if e.Kind == driver.Said {
			said = e.Text
		}
	}
	a.pending = nil
	return end, said, err
}

func (a *agent) answers(ctx context.Context, word string) error {
	end, said, err := a.ends(ctx)
	switch {
	case err != nil:
		return err
	case end.Outcome != driver.Completed:
		return fmt.Errorf("the turn ended %s", clifixture.Describe([]driver.Event{end}))
	case !strings.Contains(strings.ToLower(said), word):
		return fmt.Errorf("it said %q, without %s", said, word)
	}
	return nil
}

// kill ends the newest process as a crash does, and waits until the driver has noticed.
func (a *agent) kill(ctx context.Context) error {
	a.mu.Lock()
	program := a.started[len(a.started)-1]
	a.mu.Unlock()
	if err := syscall.Kill(-program.Process.Pid, syscall.SIGKILL); err != nil {
		return err
	}
	_, err := a.next(ctx, "the end of the process", func(e driver.Event) bool { return e.Kind == driver.Exited })
	return err
}
