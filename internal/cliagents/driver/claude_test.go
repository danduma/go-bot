package driver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// talk is a session of the Claude driver whose processes replay recordings.
type talk struct {
	*testing.T
	env      driver.Environment
	options  driver.Options
	started  atomic.Int32
	outdated atomic.Bool
	done     atomic.Int32
	conn     driver.Conn
	names    []string // pairs of an id and its name
	messages int
	*clifixture.Listener
}

// recorded returns the path of a recording from the real Claude Code.
func recorded(name string) string { return filepath.Join("testdata", "claude", name+".jsonl") }

// scripted writes a recording of our own.
func scripted(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recording.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// newTalk prepares a session whose processes replay these, one after the other.
func newTalk(t *testing.T, recordings ...string) *talk {
	t.Helper()
	k := &talk{T: t, env: clifixture.Environment(t, recordings[0])}
	k.options = driver.Options{Workspace: k.env.Files, Context: "You work for Kami.", Process: func(context.Context) (driver.Lease, error) {
		number := int(k.started.Add(1))
		if number > len(recordings) {
			return driver.Lease{}, fmt.Errorf("process %d was not expected", number)
		}
		path, err := filepath.Abs(recordings[number-1])
		env := k.env
		env.Variables = append(slices.Clone(env.Variables), clifixture.RecordingVariable+"="+path)
		return driver.Lease{Environment: env, Outdated: k.outdated.Load, Done: func() { k.done.Add(1); k.outdated.Store(false) }}, err
	}}
	return k
}

func (k *talk) open() *talk {
	k.Helper()
	return k.openWith(time.Hour, time.Millisecond)
}

func (k *talk) openWith(rest, settling time.Duration) *talk {
	k.Helper()
	conn, err := driver.OpenClaude(k.Context(), k.options, rest, settling)
	if err != nil {
		k.Fatal(err)
	}
	k.conn, k.Listener = conn, clifixture.Listen(k.T, conn)
	k.names = append(k.names, conn.SessionID(), "session")
	k.Cleanup(func() { _ = conn.Close() })
	return k
}

func (k *talk) message(text string) driver.Message {
	k.messages++
	id := uuid.NewString()
	k.names = append(k.names, id, fmt.Sprintf("m%d", k.messages))
	return driver.Message{ID: id, Text: text}
}

// send sends a message and records it, as Claude does.
func (k *talk) send(text string) driver.Message {
	k.Helper()
	m := k.give(k.message(text))
	k.keepAlso(fmt.Sprintf(`{"type":"user","uuid":"%s","message":{"content":"x"}}`, m.ID))
	return m
}

// give sends a message that the test records, or not.
func (k *talk) give(m driver.Message) driver.Message {
	k.Helper()
	if err := k.conn.Send(k.Context(), m); err != nil {
		k.Fatal(err)
	}
	return m
}

func (k *talk) close() []driver.Event {
	k.Helper()
	if err := k.conn.Close(); err != nil {
		k.Error(err)
	}
	return k.Rest()
}

// trace writes events in a short form, with names in place of ids.
func (k *talk) trace(events []driver.Event) string {
	var out []string
	writing := ""
	for _, e := range events {
		line := string(e.Kind)
		switch e.Kind {
		case driver.Text:
			writing += e.Text
			continue
		case driver.UsageChanged:
			line += fmt.Sprintf(" %d", e.Usage.Context)
		case driver.QuotaChanged:
			for _, window := range e.Quota.Windows {
				line += fmt.Sprintf(" %s=%.0f%%", window.Name, window.UsedPercent)
			}
			line += fmt.Sprintf(" blocked=%v", e.Quota.Blocked)
		case driver.Background:
			line += fmt.Sprintf(" %d %s", e.Running, e.Text)
		case driver.Applied, driver.Refused:
			line += " " + e.MessageID
		case driver.Said:
			line += " " + e.Text
			if writing != "" && writing != e.Text {
				k.Errorf("the pieces are %q, and the message is %q", writing, e.Text)
			}
			writing = ""
		case driver.ToolStarted, driver.ToolEnded:
			text, _, _ := strings.Cut(e.Text, "\n")
			line += fmt.Sprintf(" %s: %.40s", e.Label, text)
		default:
			line += " " + e.Text
		}
		if e.Outcome != "" {
			line += " " + string(e.Outcome)
		}
		if e.Failure != nil {
			line += " " + e.Failure.Code
		}
		if e.TurnID != "" {
			line += " @" + e.TurnID
		}
		out = append(out, strings.Join(strings.Fields(line), " "))
	}
	return strings.NewReplacer(k.names...).Replace(strings.Join(out, "\n"))
}

func (k *talk) want(events []driver.Event, lines ...string) {
	k.Helper()
	if got, want := k.trace(events), strings.Join(lines, "\n"); got != want {
		k.Errorf("got:\n%s\n\nwant:\n%s", got, want)
	}
}

// These replay what the real Claude Code 2.1.358 said.

func TestClaudePlainTurn(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("plain.1")).open()
	k.send("Say hello.")
	k.Until(driver.TurnEnded)
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "message Hello from the model. @m1", "usage 101 @m1", "turn.ended completed @m1", "exited")
	if k.done.Load() != 1 {
		t.Error("the lease was not given back")
	}
}

func TestClaudeUsesTools(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("tool.1")).open()
	k.send("Run it.")
	k.Until(driver.TurnEnded)
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1",
		"tool.started Bash: echo one; echo two >&2 @m1", "tool.ended Bash: one completed @m1",
		"tool.started Bash: exit 3 @m1", "tool.ended Bash: Exit code 3 failed @m1",
		"message The work is done. @m1", "usage 101 @m1", "turn.ended completed @m1", "exited")
}

func TestClaudeMessageDuringATurn(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("steer.1")).open()
	k.send("Run it.")
	k.Until(driver.ToolStarted)
	for _, text := range []string{"Also this.", "And this."} {
		m := k.message(text)
		if err := k.conn.Steer(t.Context(), m); err != nil {
			t.Fatal(err)
		}
		k.keepAlso(fmt.Sprintf(`{"type":"attachment","uuid":"%s","attachment":{"type":"queued_command","source_uuid":"%s"}}`, uuid.NewString(), m.ID))
	}
	k.Until(driver.TurnEnded)
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "tool.started Bash: sleep 1 @m1",
		"tool.ended Bash: (Bash completed with no output) completed @m1", "applied m2 @m1", "applied m3 @m1",
		"message The work is done. @m1", "usage 101 @m1", "turn.ended completed @m1", "exited")
}

func TestClaudeMessageTooLateForATurn(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("late.1")).open()
	k.send("One.")
	k.Until(driver.Text)
	k.send("Two.")
	k.send("Three.")
	k.Until(driver.TurnEnded)
	k.Until(driver.TurnEnded)
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "message First. @m1", "usage 101 @m1", "turn.ended completed @m1",
		"turn.started @m2", "applied m2 @m2", "applied m3 @m2", "message The work is done. @m2", "usage 101 @m2", "turn.ended completed @m2", "exited")
}

func TestClaudeInterrupt(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("interrupt.1")).open()
	k.send("Run it.")
	k.Until(driver.ToolStarted)
	k.give(k.message("Never mind."))
	if err := k.conn.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	k.Until(driver.TurnEnded)
	k.send("Go on.")
	k.Until(driver.TurnEnded)
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "tool.started Bash: sleep 60 @m1", "refused m2 cancelled",
		"tool.ended Bash: The user doesn't want to proceed with th failed @m1", "usage 101 @m1", "turn.ended cancelled @m1",
		"turn.started @m3", "applied m3 @m3", "message The work is done. @m3", "usage 101 @m3", "turn.ended completed @m3", "exited")
}

func TestClaudeFailures(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		code, says string
		retryable  bool
		before     []string
	}{
		"quota":      {driver.QuotaUsedUp, "5-hour limit", false, []string{"quota 5h=100% weekly=40% blocked=true @m1"}},
		"signed-out": {driver.SignInNeeded, "Not logged in", false, nil},
		"network":    {driver.NetworkDown, "Connection refused", true, []string{"notice Claude Code tries again, 1 of 1: no connection to the service network_error @m1"}},
		"no-model": {driver.ModelUnavailable, "selected model", false, []string{"notice Switched to Opus 5.5 because Opus 5.6 is not available @m1",
			"notice Switched to Opus 5 because Opus 5.5 is not available @m1"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newTalk(t, recorded(name+".1")).open()
			k.send("Hello.")
			end := k.Until(driver.TurnEnded)
			if end.Outcome != driver.Failed || end.Failure == nil || end.Failure.Code != test.code || !strings.Contains(end.Failure.Message, test.says) || end.Failure.Retryable != test.retryable {
				t.Errorf("the end is %+v, %v", end, end.Failure)
			}
			events := slices.DeleteFunc(k.close(), func(e driver.Event) bool { return e.Kind == driver.UsageChanged })
			want := slices.Concat([]string{"session session", "turn.started @m1"}, test.before, []string{"applied m1 @m1", "turn.ended failed " + test.code + " @m1", "exited"})
			k.want(events, want...)
		})
	}
}

func TestClaudeResume(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("resume.1"), recorded("resume.2")).open()
	k.send("Remember seven.")
	k.Until(driver.TurnEnded)
	k.close()
	k.keepRecord("resume")
	k.options.SessionID = k.conn.SessionID()
	k.open()
	k.send("What was it?")
	k.Until(driver.TurnEnded)
	k.want(k.close(), "session session", "turn.started @m2", "applied m2 @m2", "message It was seven. @m2", "usage 101 @m2", "turn.ended completed @m2", "exited")
}

func TestClaudeCommandInTheBackground(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("background.1")).open()
	k.send("Build it.")
	k.Until(driver.TurnEnded)
	own := k.Until(driver.TurnStarted)
	k.names = append(k.names, own.TurnID, "own")
	k.Until(driver.TurnEnded)
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "tool.started Bash: sleep 1; echo built @m1", "background 1 Work @m1",
		"tool.ended Bash: Command running in background with ID: b completed @m1", "message It is building. @m1", "usage 101 @m1", "turn.ended completed @m1",
		"background 0", "turn.started @own", "message It is built. @own", "usage 101 @own", "turn.ended completed @own", "exited")
}

// What a helper says is not Claude's answer.
func TestClaudeHelper(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("helper.1")).open()
	k.send("Use a helper.")
	k.Until(driver.TurnEnded)
	k.names = append(k.names, k.Until(driver.TurnStarted).TurnID, "own")
	k.Until(driver.TurnEnded)
	events := k.close()
	k.want(slices.DeleteFunc(events, func(e driver.Event) bool { return e.Kind == driver.UsageChanged }), "session session", "turn.started @m1", "applied m1 @m1",
		"tool.started Task: Look around @m1", "background 1 Look around @m1", "tool.ended Task: Async agent launched successfully. (This completed @m1",
		"reasoning The work is done. @m1", "background 0 @m1", "message A helper looks around. @m1", "turn.ended completed @m1",
		"turn.started @own", "message The work is done. @own", "turn.ended completed @own", "exited")
}

// keepRecord puts Claude's own record of a recording where the real one leaves it, with
// the ids of this session.
func (k *talk) keepRecord(name string) {
	k.Helper()
	data, err := os.ReadFile(recorded(name + ".record"))
	if err != nil {
		k.Fatal(err)
	}
	var first struct{ SessionID string }
	if err := json.Unmarshal(data[:bytes.IndexByte(data, '\n')], &first); err != nil || first.SessionID == "" {
		k.Fatal(err, "no session in the record")
	}
	id := k.conn.SessionID()
	k.keep(bytes.ReplaceAll(data, []byte(first.SessionID), []byte(id)))
}

func (k *talk) keepAlso(row string) {
	k.Helper()
	before, _ := os.ReadFile(filepath.Join(k.env.Private, "projects", "-work", k.conn.SessionID()+".jsonl"))
	k.keep(append(before, row+"\n"...))
}

// keep writes the record of this session.
func (k *talk) keep(data []byte) {
	k.Helper()
	folder := filepath.Join(k.env.Private, "projects", "-work")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		k.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, k.conn.SessionID()+".jsonl"), data, 0o600); err != nil {
		k.Fatal(err)
	}
}

func TestClaudeHistory(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"plain":      "[Say hello.] completed: Hello from the model.",
		"tool":       "[Run it.] completed: The work is done.",
		"steer":      "[Run it.|Also this.|And this.] completed: The work is done.",
		"late":       "[One.] completed: First.\n[|Two.\nThree.] completed: The work is done.",
		"interrupt":  "[Run it.] cancelled: \n[Go on.] completed: The work is done.",
		"quota":      "[Hello.] failed: ",
		"signed-out": "[Hello.] failed: ",
		"network":    "[Hello.] failed: ",
		"no-model":   "[Hello.] failed: ",
		"resume":     "[Remember seven.] completed: Noted.\n[What was it?] completed: It was seven.",
		"background": "[Build it.] completed: It is building.\n[] completed: It is built.",
		"helper":     "[Use a helper.] completed: A helper looks around.\n[] completed: The work is done.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newTalk(t, recorded("plain.1")).open()
			k.keepRecord(name)
			turns, err := k.conn.History(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var lines []string
			for _, turn := range turns {
				var texts []string
				for _, m := range turn.Messages {
					if uuid.Validate(m.ID) != nil || m.Queued {
						t.Errorf("a message is %+v", m)
					}
					texts = append(texts, m.Text)
				}
				if len(turn.Messages) > 0 && turn.ID != turn.Messages[0].ID || turn.ID == "" {
					t.Errorf("the turn is %+v", turn)
				}
				lines = append(lines, fmt.Sprintf("[%s] %s: %s", strings.Join(texts, "|"), turn.Outcome, turn.Final))
			}
			if got := strings.Join(lines, "\n"); got != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// codeOf returns the code of a failure.
func codeOf(err error) string {
	var failure *enginebridge.Error
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}
