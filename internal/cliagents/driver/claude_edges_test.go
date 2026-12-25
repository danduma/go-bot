package driver_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/cliagents/driver"
	"kami/internal/executor"
	"kami/internal/testsupport/clifixture"
)

// Lines that the real Claude Code writes, without what the driver does not read.
var claudeHello = []string{
	`{"in":{"type":"control_request","request_id":"$hello","request":{"subtype":"initialize"}}}`,
	`{"out":{"type":"control_response","response":{"subtype":"success","request_id":"$hello","response":{"models":[{"value":"default"}]}}}}`,
}

func hears(name string) string { return `{"in":{"type":"user","uuid":"$` + name + `","...":true}}` }

func begins(name string) []string {
	return []string{`{"out":{"type":"command_lifecycle","command_uuid":"$` + name + `","state":"queued"}}`,
		`{"out":{"type":"command_lifecycle","command_uuid":"$` + name + `","state":"started"}}`}
}

func repeats(name string) string {
	return `{"out":{"type":"user","isReplay":true,"uuid":"$` + name + `","message":{"content":"x"}}}`
}

func says(text string) string {
	return `{"out":{"type":"assistant","message":{"id":"msg_1","content":[{"type":"text","text":"` + text + `"}]}}}`
}

const (
	ends    = `{"out":{"type":"result","subtype":"success","is_error":false,"terminal_reason":"completed","result":"Done."}}`
	aborted = `{"out":{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_streaming"}}`
)

func joined(parts ...any) []string {
	var all []string
	for _, part := range parts {
		switch part := part.(type) {
		case string:
			all = append(all, part)
		case []string:
			all = append(all, part...)
		}
	}
	return all
}

func eventually(t *testing.T, what string, happened func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !happened(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited too long for %s", what)
		}
	}
}

// arguments starts programs and keeps the arguments of the last one.
type arguments struct {
	clifixture.Unconfined
	all []string
}

func (a *arguments) Program(access executor.Access, environment []string, path string, all ...string) (*executor.Program, error) {
	a.all = all
	return a.Unconfined.Program(access, environment, path, all...)
}

func TestClaudeCrash(t *testing.T) {
	t.Parallel()
	whole := strings.TrimSuffix(strings.TrimPrefix(says("Whole."), `{"out":`), `}`)
	quoted, _ := json.Marshal(whole)
	for name, test := range map[string]struct {
		lines    []string
		recorded bool // the message is in Claude's record
		want     []string
	}{
		"in the middle of a line": {joined(hears("m"), begins("m"), repeats("m"), says("One."), `{"raw":"{\"type\":\"assist"}`, `{"exit":1}`), true,
			[]string{"turn.started @m1", "applied m1 @m1", "message One. @m1", "turn.ended failed agent_crashed @m1", "exited agent_crashed"}},
		"after a line without its end": {joined(hears("m"), begins("m"), repeats("m"), `{"raw":`+string(quoted)+`}`, `{"exit":1}`), true,
			[]string{"turn.started @m1", "applied m1 @m1", "message Whole. @m1", "turn.ended failed agent_crashed @m1", "exited agent_crashed"}},
		"before the message was recorded": {joined(hears("m"), `{"exit":137}`), false,
			[]string{"refused m1", "exited agent_crashed"}},
		"after the message was repeated, but before it was recorded": {joined(hears("m"), begins("m"), repeats("m"), `{"exit":137}`), false,
			[]string{"turn.started @m1", "refused m1", "turn.ended failed agent_crashed @m1", "exited agent_crashed"}},
		"after a tool was started, but before the message was recorded": {joined(hears("m"), begins("m"), repeats("m"),
			`{"out":{"type":"assistant","message":{"id":"msg_1","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"push"}}]}}}`, `{"exit":137}`), false,
			[]string{"turn.started @m1", "tool.started Bash: push @m1", "refused m1 @m1", "turn.ended failed agent_crashed @m1", "exited agent_crashed"}},
		"after the message was recorded": {joined(hears("m"), begins("m"), `{"exit":137}`), true,
			[]string{"turn.started @m1", "applied m1 @m1", "turn.ended failed agent_crashed @m1", "exited agent_crashed"}},
		"because of a line that says nothing to Kami": {joined(hears("m"), begins("m"), repeats("m"), says("One."), `{"raw":"<html>\n"}`, `{"exit":1}`), true,
			[]string{"turn.started @m1", "applied m1 @m1", "message One. @m1", "turn.ended failed protocol_error @m1", "exited protocol_error"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newTalk(t, scripted(t, joined(claudeHello, test.lines[0], `{"after":300}`, test.lines[1:])...)).open()
			m := k.give(k.message("Go on."))
			if test.recorded {
				k.keep([]byte(`{"type":"user","uuid":"` + m.ID + `","message":{"content":"Go on."}}` + "\n" + `{"type":"assi`))
			}
			k.want(k.Rest(), append([]string{"session session"}, test.want...)...)
			err := k.conn.Send(t.Context(), k.message("More."))
			if want := strings.Fields(test.want[len(test.want)-1])[1]; codeOf(err) != want {
				t.Errorf("a later message: %v", err)
			}
			var exit driver.Exit
			if !errors.As(err, &exit) || exit.Code == 0 {
				t.Errorf("the reason was lost: %v", err)
			}
			if k.done.Load() != 1 {
				t.Error("the lease was not given back")
			}
		})
	}
}

// What Kami cannot read of the end of a turn is an error of the protocol, not a success.
func TestClaudeUnreadableEnd(t *testing.T) {
	t.Parallel()
	k := newTalk(t, scripted(t, joined(claudeHello, hears("m"), begins("m"), repeats("m"), says("One."), `{"out":{"type":"result","is_error":"perhaps"}}`)...)).open()
	k.send("Go on.")
	if end := k.Until(driver.TurnEnded); end.Failure == nil || end.Failure.Code != driver.ProtocolError {
		t.Errorf("%+v", end)
	}
}

func TestClaudePassesOverWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	k := newTalk(t, scripted(t, joined(claudeHello, hears("m"), begins("m"),
		`{"out":{"type":"hologram","message":7}}`, `{"out":{"type":"system","subtype":"moon_phase","status":{"full":true}}}`, `{"raw":"\n"}`,
		`{"out":{"type":"rate_limit_event","rate_limit_info":"soon"}}`,
		`{"out":{"type":"control_request","request_id":"q1","request":{"subtype":"can_use_tool"}}}`,
		`{"in":{"type":"control_response","response":{"subtype":"error","request_id":"q1","error":"$_"}}}`,
		repeats("m"), `{"out":{"type":"assistant","message":{"id":"msg_1","content":[{"type":"hologram","text":7},{"type":"text","text":"Still here."}]}}}`, ends)...)).open()
	k.send("Go on.")
	k.Until(driver.TurnEnded)
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "message Still here. @m1", "turn.ended completed @m1", "exited")
}

// The pipe between them is small, so these would block a driver that waits for its reader.
func TestClaudeLongLinesAndASlowReader(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("0123456789abcdef", 1<<18) // 4 MB
	lines := joined(claudeHello, hears("m"), begins("m"), repeats("m"))
	for range 10_000 {
		lines = append(lines, `{"out":{"type":"stream_event","api_message_id":"msg_0","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"ab"}}}}`)
	}
	lines = append(lines, says(long), ends)
	k := newTalk(t, scripted(t, lines...))
	conn, err := driver.Claude{}.Open(t.Context(), k.options)
	if err != nil {
		t.Fatal(err)
	}
	// Nobody reads events yet. Larger than a pipe, both ways.
	m := k.message(long)
	k.conn = conn
	k.give(m)
	k.keepAlso(`{"type":"user","uuid":"` + m.ID + `","message":{"content":"x"}}`)
	time.Sleep(time.Second)
	heard := clifixture.Listen(t, conn)
	heard.Until(driver.TurnEnded)
	if err := conn.Close(); err != nil {
		t.Error(err)
	}
	text, said := 0, ""
	for _, event := range heard.Rest() {
		switch event.Kind {
		case driver.Text:
			text += len(event.Text)
		case driver.Said:
			said += event.Text
		}
	}
	if text != 20_000 || said != long {
		t.Errorf("%d characters came in pieces and %d in a message", text, len(said))
	}
}

func TestClaudeRestsAndGoesOn(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("resume.1"), recorded("resume.2")).openWith(500*time.Millisecond, time.Millisecond)
	k.send("Remember seven.")
	k.Until(driver.TurnEnded)
	k.keepRecord("resume")
	eventually(t, "the idle process to be closed", func() bool { return k.done.Load() == 1 })
	k.send("What was it?")
	k.Until(driver.TurnEnded)
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "message Noted. @m1", "usage 101 @m1", "turn.ended completed @m1",
		"turn.started @m2", "applied m2 @m2", "message It was seven. @m2", "usage 101 @m2", "turn.ended completed @m2", "exited")
	if k.started.Load() != 2 || k.done.Load() != 2 {
		t.Errorf("%d processes, %d ended", k.started.Load(), k.done.Load())
	}
}

// A session that was never used has nothing to resume.
func TestClaudeRestsBeforeItsFirstMessage(t *testing.T) {
	t.Parallel()
	k := newTalk(t, scripted(t, claudeHello...), recorded("plain.1")).openWith(100*time.Millisecond, time.Millisecond)
	eventually(t, "the idle process to be closed", func() bool { return k.done.Load() == 1 })
	k.send("Say hello.")
	k.Until(driver.TurnEnded)
	if said := k.trace(k.close()); strings.Count(said, "session session") != 1 {
		t.Errorf("the session has another id:\n%s", said)
	}
}

// Claude cannot resume a conversation whose only message was withdrawn, nor begin
// another one with its id.
func TestClaudeLeavesAnEmptyConversation(t *testing.T) {
	t.Parallel()
	k := newTalk(t, scripted(t, claudeHello...), recorded("plain.1")).openWith(300*time.Millisecond, time.Millisecond)
	first := k.conn.SessionID()
	k.keep([]byte(`{"type":"queue-operation","operation":"enqueue","content":"Never mind."}` + "\n"))
	eventually(t, "the idle process to be closed", func() bool { return k.done.Load() == 1 })
	k.send("Say hello.")
	k.Until(driver.TurnEnded)
	second := k.conn.SessionID()
	k.names = append(k.names, second, "another")
	if first == second {
		t.Error("the id was used again")
	}
	k.want(k.close()[:3], "session session", "session another", "turn.started @m1")
}

func TestClaudeDoesNotRestWhileItWorks(t *testing.T) {
	t.Parallel()
	tasks := func(count int) string {
		return `{"out":{"type":"system","subtype":"background_tasks_changed","tasks":[` + strings.TrimSuffix(strings.Repeat(`{"description":"build"},`, count), ",") + `]}}`
	}
	long := `{"after":600}`
	k := newTalk(t, scripted(t, joined(claudeHello, hears("m"), long, begins("m"), repeats("m"), long, says("One."), tasks(1), ends, long, tasks(2), long, tasks(0))...)).
		openWith(200*time.Millisecond, time.Millisecond)
	k.send("Go on.")
	k.outdated.Store(true)
	k.Find("the last of the commands", func(e driver.Event) bool { return e.Kind == driver.Background && e.Running == 0 })
	if k.done.Load() != 0 {
		t.Error("the process was closed while it had something to do")
	}
	eventually(t, "the idle process to be closed", func() bool { return k.done.Load() == 1 })
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "message One. @m1", "background 1 build @m1", "turn.ended completed @m1",
		"background 2 build build", "background 0", "exited")
}

func TestClaudeChangesToANewVersion(t *testing.T) {
	t.Parallel()
	k := newTalk(t, recorded("resume.1"), recorded("resume.2")).open()
	k.send("Remember seven.")
	k.Until(driver.TurnEnded)
	k.keepRecord("resume")
	k.outdated.Store(true)
	time.Sleep(50 * time.Millisecond)
	if k.done.Load() != 0 {
		t.Error("the process was closed before there was a message")
	}
	k.send("What was it?")
	k.Until(driver.TurnEnded)
	k.close()
	if k.started.Load() != 2 {
		t.Errorf("%d processes", k.started.Load())
	}
}

// With a command in the background, a message goes to the old version.
func TestClaudeKeepsAnOldVersionThatStillWorks(t *testing.T) {
	t.Parallel()
	k := newTalk(t, scripted(t, joined(claudeHello, hears("m"), begins("m"), repeats("m"), `{"out":{"type":"system","subtype":"background_tasks_changed","tasks":[{"description":"serve"}]}}`, ends,
		hears("n"), begins("n"), repeats("n"), says("Two."), ends)...)).open()
	k.send("Serve it.")
	k.Until(driver.TurnEnded)
	k.outdated.Store(true)
	time.Sleep(50 * time.Millisecond)
	k.send("Go on.")
	k.Until(driver.TurnEnded)
	k.close()
	if k.started.Load() != 1 {
		t.Errorf("%d processes", k.started.Load())
	}
}

// Claude takes a message that it gave back for one that it has had, and would drop it.
func TestClaudeGetsAWithdrawnMessageAgain(t *testing.T) {
	t.Parallel()
	first := scripted(t, joined(claudeHello, hears("m"), begins("m"), repeats("m"), says("One."), hears("n"),
		`{"in":{"type":"control_request","request_id":"$stop","request":{"subtype":"interrupt","cancel_queued":true}}}`,
		`{"out":{"type":"control_response","response":{"subtype":"success","request_id":"$stop","response":{"cancelled":["$n"]}}}}`, aborted)...)
	k := newTalk(t, first, scripted(t, joined(claudeHello, hears("n"), begins("n"), repeats("n"), says("Two."), ends)...)).open()
	m := k.send("Go on.")
	k.Until(driver.Said)
	n := k.give(k.message("And this."))
	if err := k.conn.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	k.Until(driver.TurnEnded)
	k.keep([]byte(`{"type":"user","uuid":"` + m.ID + `","message":{"content":"Go on."}}` + "\n"))
	k.give(n)
	k.keepAlso(`{"type":"user","uuid":"` + n.ID + `","message":{"content":"x"}}`)
	k.Until(driver.TurnEnded)
	if err := k.conn.Send(t.Context(), n); err == nil {
		t.Error("a message was sent again after it had been applied")
	}
	k.want(k.close(), "session session", "turn.started @m1", "applied m1 @m1", "message One. @m1", "refused m2 cancelled", "turn.ended cancelled @m1",
		"turn.started @m2", "applied m2 @m2", "message Two. @m2", "turn.ended completed @m2", "exited")
}

// Only the end that Kami asked for is a cancelled turn.
func TestClaudeFailsWhileItIsInterrupted(t *testing.T) {
	t.Parallel()
	stop := `{"in":{"type":"control_request","request_id":"$stop","request":"$_"}}`
	stopped := `{"out":{"type":"control_response","response":{"subtype":"success","request_id":"$stop","response":{"cancelled":[]}}}}`
	for name, test := range map[string]struct {
		lines []string
		want  string
	}{
		"it failed first":    {[]string{`{"out":{"type":"result","subtype":"success","is_error":true,"terminal_reason":"api_error","api_error_status":529,"result":"Overloaded"}}`, stopped}, "turn.ended failed engine_unavailable @m1"},
		"it was done first":  {[]string{ends, stopped}, "turn.ended completed @m1"},
		"it was interrupted": {[]string{stopped, aborted}, "turn.ended cancelled @m1"},
		"it crashed":         {[]string{stopped, `{"exit":1}`}, "turn.ended cancelled @m1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newTalk(t, scripted(t, joined(claudeHello, hears("m"), begins("m"), repeats("m"), says("One."), stop, test.lines)...)).open()
			k.send("Go on.")
			k.Until(driver.Said)
			if err := k.conn.Interrupt(t.Context()); err != nil {
				t.Fatal(err)
			}
			if end := k.trace([]driver.Event{k.Until(driver.TurnEnded)}); end != test.want {
				t.Errorf("%s, want %s", end, test.want)
			}
		})
	}
	// Nobody asked for this one.
	k := newTalk(t, scripted(t, joined(claudeHello, hears("m"), begins("m"), repeats("m"), aborted)...)).open()
	k.send("Go on.")
	if end := k.Until(driver.TurnEnded); end.Outcome != driver.Failed {
		t.Errorf("%+v", end)
	}
}

func TestClaudeInterruptWithNothingToDo(t *testing.T) {
	t.Parallel()
	k := newTalk(t, scripted(t, claudeHello...)).open()
	if err := k.conn.Interrupt(t.Context()); err != nil {
		t.Error(err)
	}
	k.want(k.close(), "session session", "exited")
	if err := k.conn.Send(t.Context(), k.message("Too late.")); err == nil {
		t.Error("a closed session took a message")
	}
}

func TestClaudeDoesNotStart(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		lines   []string
		session string
		code    string
		says    string
	}{
		"it does not know an option": {[]string{`{"err":"error: unknown option '--input-format'"}`, `{"exit":1}`}, "", driver.ProtocolError, "unknown option"},
		"it refuses the request": {[]string{claudeHello[0], `{"out":{"type":"control_response","response":{"subtype":"error","request_id":"$hello","error":"Unsupported"}}}`}, "",
			driver.ProtocolError, "Unsupported"},
		"it answers with something else": {[]string{claudeHello[0], `{"out":{"type":"control_response","response":{"subtype":"success","request_id":"$hello","response":{"models":"all"}}}}`}, "",
			driver.ProtocolError, "read an answer"},
		"it ends at once":                  {[]string{`{"err":"out of memory"}`, `{"exit":134}`}, "", driver.Unavailable, "out of memory"},
		"Kami asks for an unknown session": {nil, uuid.NewString(), driver.SessionMissing, "no conversation"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newTalk(t, scripted(t, test.lines...))
			k.options.SessionID = test.session
			_, err := driver.Claude{}.Open(t.Context(), k.options)
			if codeOf(err) != test.code || !strings.Contains(err.Error(), test.says) {
				t.Errorf("%s: %v", codeOf(err), err)
			}
			if k.done.Load() != k.started.Load() {
				t.Error("the lease was not given back")
			}
		})
	}
	t.Run("it says nothing", func(t *testing.T) {
		t.Parallel()
		k := newTalk(t, scripted(t, claudeHello[0], `{"err":"thinking"}`, `{"after":60000}`))
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		_, err := driver.Claude{}.Open(ctx, k.options)
		if !errors.Is(err, context.DeadlineExceeded) || codeOf(err) != driver.Unavailable || !strings.Contains(err.Error(), "thinking") {
			t.Errorf("%v", err)
		}
	})
}

// Claude stops reading, and the message does not fit into the pipe.
func TestClaudeDoesNotTakeAMessage(t *testing.T) {
	t.Parallel()
	k := newTalk(t, scripted(t, joined(claudeHello, `{"after":60000}`)...)).open()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := k.conn.Send(ctx, k.message(strings.Repeat("x", 4<<20))); err != nil {
		t.Fatal(err)
	}
	// A part was written, so its fate comes as an event.
	k.want(k.Rest(), "session session", "refused m1", "exited agent_crashed")
}

const token = "the-token-of-this-session"

func TestClaudeKeepsSecrets(t *testing.T) {
	t.Parallel()
	lines := joined(claudeHello, hears("m"), begins("m"), repeats("m"), says("The token is "+token+"."),
		`{"out":{"type":"assistant","message":{"id":"msg_2","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"echo `+token+`"}}]}}}`,
		`{"out":{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"`+token+`"}]}}}`,
		`{"out":{"type":"result","is_error":true,"terminal_reason":"api_error","result":"bad `+token+`"}}`, hears("n"), `{"err":"`+token+`"}`, `{"exit":1}`)
	k := newTalk(t, scripted(t, lines...))
	k.env.Variables = slices.DeleteFunc(k.env.Variables, func(entry string) bool { return strings.HasPrefix(entry, driver.SessionVariable+"=") })
	k.env.Variables = append(k.env.Variables, driver.SessionVariable+"="+token)
	k.options.Tools = driver.ToolServer{Command: "/kami", Arguments: []string{"mcp"}, Variables: []string{driver.SessionVariable + "=" + token, "HOME=/home/a=b"}}
	k.options.Context = "Always be kind."
	seen := &arguments{}
	k.env.Programs = seen
	k.open()
	k.send("Go on.")
	k.Until(driver.TurnEnded)
	k.send("More.")
	for _, event := range k.Rest() {
		data, _ := json.Marshal(event)
		if bytes.Contains(data, []byte(token)) {
			t.Errorf("an event has the token: %s", data)
		}
	}
	if err := k.conn.Send(t.Context(), k.message("More.")); err == nil || strings.Contains(fmt.Sprintf("%v %+v", err, errors.Unwrap(err)), token) {
		t.Errorf("an error has the token: %v", err)
	}
	if all := strings.Join(seen.all, " "); strings.Contains(all, token) || strings.Contains(all, "kind") {
		t.Errorf("the arguments are %s", all)
	}
	after := func(option string) []byte {
		at := slices.Index(seen.all, option)
		if at < 0 {
			t.Fatalf("no %s in %q", option, seen.all)
		}
		path := seen.all[at+1]
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Dir(path) != k.env.Tools || info.Mode().Perm() != 0o600 {
			t.Errorf("%s has the mode %v", path, info.Mode())
		}
		data, _ := os.ReadFile(path)
		return data
	}
	if text := after("--append-system-prompt-file"); string(text) != "Always be kind." {
		t.Errorf("the instructions are %q", text)
	}
	var settings struct {
		Servers map[string]struct {
			Type, Command string
			Args          []string
			Env           map[string]string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(after("--mcp-config"), &settings); err != nil {
		t.Fatal(err)
	}
	if server := settings.Servers["kami"]; len(settings.Servers) != 1 || server.Command != "/kami" || !slices.Equal(server.Args, []string{"mcp"}) ||
		server.Env[driver.SessionVariable] != token || server.Env["HOME"] != "/home/a=b" {
		t.Errorf("the tools are %+v", settings)
	}
}

func TestClaudeModelAndEffort(t *testing.T) {
	t.Parallel()
	k := newTalk(t, scripted(t, claudeHello...))
	seen := &arguments{}
	k.env.Programs = seen
	k.options.Model, k.options.Effort = "--help", "high"
	k.open()
	if !slices.Contains(seen.all, "--model=--help") || !slices.Contains(seen.all, "--effort=high") {
		t.Errorf("the arguments are %q", seen.all)
	}
}

func TestClaudeMessages(t *testing.T) {
	t.Parallel()
	folder, id := t.TempDir(), uuid.NewString()
	image, file, large := filepath.Join(folder, "a.png"), filepath.Join(folder, "b.txt"), filepath.Join(folder, "c.png")
	png := append([]byte("\x89PNG\r\n\x1a\n"), "tiny"...)
	for path, data := range map[string][]byte{image: png, file: []byte("text"), large: append(slices.Clone(png), make([]byte, 4<<20)...)} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	inline := `{"source":{"data":"` + base64.StdEncoding.EncodeToString(png) + `","media_type":"image/png","type":"base64"},"type":"image"}`
	for name, test := range map[string]struct {
		message driver.Message
		want    string // "" for an error
	}{
		"text":                    {driver.Message{ID: id, Text: "One\ntwo <b>"}, `"One\ntwo \u003cb\u003e"`},
		"not a command":           {driver.Message{ID: id, Text: "/clear"}, `" /clear"`},
		"a file":                  {driver.Message{ID: id, Text: "Read.", Files: []string{file}}, fmt.Sprintf(`"Read.\n\nAttached files:\n- %s"`, file)},
		"an image":                {driver.Message{ID: id, Text: "Look.", Images: []string{image}}, `[` + inline + `,{"text":"Look.","type":"text"}]`},
		"an image and no command": {driver.Message{ID: id, Text: "/clear", Images: []string{image}}, `[` + inline + `,{"text":" /clear","type":"text"}]`},
		"only an image":           {driver.Message{ID: id, Images: []string{image}}, `[` + inline + `]`},
		"a large image":           {driver.Message{ID: id, Text: "Look.", Images: []string{large}}, fmt.Sprintf(`"Look.\n\nAttached files:\n- %s"`, large)},
		"nothing":                 {driver.Message{ID: id, Text: " \n"}, ""},
		"no image there":          {driver.Message{ID: id, Images: []string{folder + "/none.png"}}, ""},
		"an id of another kind":   {driver.Message{ID: "m-1", Text: "One"}, ""},
	} {
		line, err := driver.ClaudeMessage(test.message)
		if test.want == "" {
			if err == nil {
				t.Errorf("%s: %s", name, line)
			}
			continue
		}
		want := `{"message":{"content":` + test.want + `,"role":"user"},"parent_tool_use_id":null,"session_id":"","type":"user","uuid":"` + id + `"}`
		if err != nil || string(line) != want {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, line, want)
		}
	}
}

func TestClaudeModelsAndQuota(t *testing.T) {
	t.Parallel()
	recording, err := os.ReadFile(recorded("plain.1"))
	if err != nil {
		t.Fatal(err)
	}
	steps := strings.Split(string(recording), "\n")
	models, err := driver.Claude{}.Models(t.Context(), clifixture.Environment(t, scripted(t, steps[1:3]...)))
	if err != nil || len(models) < 3 || !models[0].Default || models[0].ID != "default" || models[1].Default || models[1].Name != "Opus" || !slices.Contains(models[1].Efforts, "xhigh") {
		t.Errorf("%+v %v", models, err)
	}
	answer := func(response string) driver.Environment {
		response = strings.ReplaceAll(response, "\n", "")
		return clifixture.Environment(t, scripted(t, `{"in":{"type":"control_request","request_id":"$ask","request":{"subtype":"get_usage","...":true}}}`,
			`{"out":{"type":"control_response","response":{"subtype":"success","request_id":"$ask","response":`+response+`}}}`))
	}
	quota, err := driver.Claude{}.Quota(t.Context(), answer(`{"subscription_type":"max","rate_limits_available":true,"rate_limits":{
		"five_hour":{"utilization":12.5,"resets_at":"2026-12-25T09:00:00.5+00:00"},"seven_day":{"utilization":40,"resets_at":"2026-12-30T09:00:00+00:00"},
		"seven_day_opus":{"utilization":100,"resets_at":"2026-12-30T09:00:00+00:00"},"seven_day_sonnet":null,"extra_usage":{"is_enabled":false,"utilization":null}}}`))
	quota.CheckedAt = time.Time{}
	if want := "{Known:true Plan:max Windows:[{Name:5h UsedPercent:12.5 ResetsAt:2026-12-25 09:00:00.5 +0000 UTC Partial:false} {Name:weekly UsedPercent:40 ResetsAt:2026-12-30 09:00:00 +0000 UTC Partial:false} " +
		"{Name:weekly opus UsedPercent:100 ResetsAt:2026-12-30 09:00:00 +0000 UTC Partial:true}] Blocked:false CheckedAt:0001-01-01 00:00:00 +0000 UTC}"; err != nil || fmt.Sprintf("%+v", quota) != want {
		t.Errorf("%+v %v", quota, err)
	}
	quota, err = driver.Claude{}.Quota(t.Context(), answer(`{"subscription_type":null,"rate_limits_available":false,"rate_limits":null}`))
	if err != nil || quota.Known || quota.Blocked {
		t.Errorf("an account with a key: %+v %v", quota, err)
	}
}
