package driver_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// rpcTalk is a session of the Codex or the ACP driver whose processes replay recordings.
type rpcTalk struct {
	*talk
	start func(context.Context, driver.Options, time.Duration) (driver.Conn, error)
}

func codexTalk(t *testing.T, recordings ...string) *rpcTalk {
	t.Helper()
	return &rpcTalk{newTalk(t, recordings...), driver.OpenCodex}
}

func agyTalk(t *testing.T, recordings ...string) *rpcTalk {
	t.Helper()
	return &rpcTalk{newTalk(t, recordings...), driver.OpenACP}
}

func (k *rpcTalk) open() *rpcTalk { k.Helper(); return k.openFor(time.Hour) }

func (k *rpcTalk) openFor(rest time.Duration) *rpcTalk {
	k.Helper()
	conn, err := k.start(k.Context(), k.options, rest)
	if err != nil {
		k.Fatal(err)
	}
	k.conn, k.Listener = conn, clifixture.Listen(k.T, conn)
	k.names = append(k.names, conn.SessionID(), "session")
	k.Cleanup(func() { _ = conn.Close() })
	return k
}

func (k *rpcTalk) say(text string) driver.Message { k.Helper(); return k.give(k.message(text)) }

func (k *rpcTalk) interrupt() {
	k.Helper()
	if err := k.conn.Interrupt(k.Context()); err != nil {
		k.Fatal(err)
	}
}

// expect compares all events up to the end. Turns that the CLI named are t1, t2 and so
// on. Usage has its own test.
func (k *rpcTalk) expect(lines ...string) {
	k.Helper()
	events := slices.DeleteFunc(k.close(), func(e driver.Event) bool { return e.Kind == driver.UsageChanged })
	turns := 0
	for _, e := range events {
		if e.Kind == driver.TurnStarted && !slices.Contains(k.names, e.TurnID) {
			turns++
			k.names = append(k.names, e.TurnID, fmt.Sprintf("t%d", turns))
		}
	}
	k.want(events, append(append([]string{"session session"}, lines...), "exited")...)
}

func codexRecording(name string) string { return filepath.Join("testdata", "codex", name+".jsonl") }
func agyRecording(name string) string   { return filepath.Join("testdata", "agy", name+".jsonl") }

// These replay what the real programs said, codex 0.180.0 and agy 1.6.4.

func TestCodexRecordings(t *testing.T) {
	t.Parallel()
	ended := func(k *rpcTalk) driver.Event { k.Helper(); return k.Until(driver.TurnEnded) }
	for name, test := range map[string]struct {
		play func(*rpcTalk)
		want []string
	}{
		"plain": {func(k *rpcTalk) { k.say("Say hello."); ended(k) },
			[]string{"turn.started @t1", "applied m1 @t1", "message Hello from the model. @t1", "turn.ended completed @t1"}},
		"tool": {func(k *rpcTalk) { k.say("Run it."); ended(k) },
			[]string{"turn.started @t1", "applied m1 @t1", "tool.started shell: echo one @t1", "tool.ended shell: one completed @t1",
				"tool.started shell: exit 3 @t1", "tool.ended shell: failed @t1", "message The work is done. @t1", "turn.ended completed @t1"}},
		"steer": {func(k *rpcTalk) {
			k.say("Run it.")
			k.Until(driver.ToolStarted)
			k.say("Also this.")
			k.say("And this.")
			ended(k)
		},
			[]string{"turn.started @t1", "applied m1 @t1", "tool.started shell: sleep 1 @t1", "tool.ended shell: completed @t1", "applied m2 @t1", "applied m3 @t1",
				"message The work is done. @t1", "turn.ended completed @t1"}},
		// Codex accepted the second message and lost it. It also left the command running,
		// so the recording has the request to stop that.
		"interrupt": {func(k *rpcTalk) {
			k.say("Run it.")
			k.Until(driver.ToolStarted)
			k.say("Never mind.")
			k.interrupt()
			ended(k)
			k.say("Go on.")
			ended(k)
		}, []string{"turn.started @t1", "applied m1 @t1", "tool.started shell: sleep 60 @t1", "tool.ended shell: cancelled @t1", "turn.ended cancelled @t1", "refused m2 cancelled",
			"turn.started @t2", "applied m3 @t2", "message The work is done. @t2", "turn.ended completed @t2"}},
		"early": {func(k *rpcTalk) { k.say("Run it."); k.interrupt(); ended(k) },
			[]string{"turn.started @t1", "applied m1 @t1", "turn.ended cancelled @t1"}},
		"background": {func(k *rpcTalk) {
			k.say("Build it.")
			ended(k)
			k.Find("the end of the command", func(e driver.Event) bool { return e.Kind == driver.Background && e.Running == 0 })
		}, []string{"turn.started @t1", "applied m1 @t1", "tool.started shell: sleep 2; echo built @t1", "message It is building. @t1", "turn.ended completed @t1",
			"background 1 sleep 2; echo built", "tool.ended shell: built completed @t1", "background 0"}},
		"quota": {func(k *rpcTalk) { k.say("Hello."); ended(k) },
			[]string{"turn.started @t1", "applied m1 @t1", "quota 5h=100% weekly=40% blocked=true @t1", "turn.ended failed quota_exceeded @t1"}},
		// "Another try" does not end the turn.
		"retry": {func(k *rpcTalk) { k.say("Hello."); ended(k) },
			[]string{"turn.started @t1", "applied m1 @t1", "notice Reconnecting... 1/1: We’re currently experiencing high demand, which may cause temporary errors. network_error @t1",
				"turn.ended failed engine_unavailable @t1"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := codexTalk(t, codexRecording(name+".1")).open()
			test.play(k)
			k.expect(test.want...)
		})
	}
}

func TestAgyRecordings(t *testing.T) {
	t.Parallel()
	ended := func(k *rpcTalk) driver.Event { k.Helper(); return k.Until(driver.TurnEnded) }
	for name, test := range map[string]struct {
		play func(*rpcTalk)
		want []string
	}{
		"plain": {func(k *rpcTalk) { k.say("Say hello."); ended(k) },
			[]string{"turn.started @m1", "applied m1 @m1", "message Hello from the model. @m1", "turn.ended completed @m1"}},
		// Both permissions are given.
		"tool": {func(k *rpcTalk) { k.say("Run it."); ended(k) },
			[]string{"turn.started @m1", "applied m1 @m1", "tool.started run_command: echo one @m1", "tool.ended run_command: Command exited with code 0. completed @m1",
				"tool.started run_command: exit 3 @m1", "tool.ended run_command: Command exited with code 3. failed @m1", "message The work is done. @m1", "turn.ended completed @m1"}},
		// Each message ends the request before it, and the turn goes on.
		"steer": {func(k *rpcTalk) {
			k.say("Run it.")
			k.Until(driver.ToolStarted)
			k.say("Also this.")
			k.say("And this.")
			ended(k)
		},
			[]string{"turn.started @m1", "applied m1 @m1", "tool.started run_command: sleep 1 @m1", "applied m2 @m1", "applied m3 @m1",
				"tool.ended run_command: Command exited with code 0. completed @m1", "message The work is done. @m1", "turn.ended completed @m1"}},
		"early": {func(k *rpcTalk) { k.say("Run it."); k.interrupt(); ended(k) },
			[]string{"turn.started @m1", "applied m1 @m1", "turn.ended cancelled @m1"}},
		"background": {func(k *rpcTalk) { k.say("Build it."); ended(k) },
			[]string{"turn.started @m1", "applied m1 @m1", "tool.started run_command: sleep 2; echo built @m1", "message It is building. @m1",
				"tool.ended run_command: Duration: 2s completed @m1", "message It is built. @m1", "turn.ended completed @m1"}},
		"signed-out": {func(k *rpcTalk) { k.say("Hello."); ended(k) },
			[]string{"turn.started @m1", "applied m1 @m1", "turn.ended failed authentication_required @m1"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := agyTalk(t, agyRecording(name+".1")).open()
			test.play(k)
			k.expect(test.want...)
		})
	}
}

func TestRPCUsage(t *testing.T) {
	t.Parallel()
	for name, k := range map[string]*rpcTalk{"codex": codexTalk(t, codexRecording("tool.1")), "agy": agyTalk(t, agyRecording("tool.1"))} {
		k.open().say("Run it.")
		// Three requests of 60 new and 40 known tokens.
		if usage := k.Until(driver.UsageChanged).Usage; *usage != (driver.Usage{Input: 180, CachedInput: 120, Output: 15, Context: 105}) {
			t.Errorf("%s: %+v", name, *usage)
		}
		k.close()
	}
}

// A resumed session knows what was said, and does not report it as new.
func TestRPCResume(t *testing.T) {
	t.Parallel()
	for name, k := range map[string]*rpcTalk{
		"codex": codexTalk(t, codexRecording("resume.1"), codexRecording("resume.2")),
		"agy":   agyTalk(t, agyRecording("resume.1"), agyRecording("resume.2")),
	} {
		t.Run(name, func(t *testing.T) {
			k.T = t
			k.open()
			first := k.say("Remember seven.")
			k.Until(driver.TurnEnded)
			k.close()
			k.options.SessionID = k.conn.SessionID()
			k.open()
			turns, err := k.conn.History(t.Context())
			if err != nil || len(turns) != 1 || turns[0].Final != "Noted." || turns[0].Outcome != driver.Completed || turns[0].ID == "" ||
				len(turns[0].Messages) != 1 || turns[0].Messages[0].Text != "Remember seven." {
				t.Fatalf("%+v %v", turns, err)
			}
			// agy keeps no ids of messages.
			if id := turns[0].Messages[0].ID; name == "codex" && id == "" || id != "" && id != first.ID && name == "agy" {
				t.Errorf("the message is %q", id)
			}
			k.say("What was it?")
			k.Until(driver.TurnEnded)
			turn := map[string]string{"codex": "t1", "agy": "m2"}[name]
			k.expect("turn.started @"+turn, "applied m2 @"+turn, "message It was seven. @"+turn, "turn.ended completed @"+turn)
		})
	}
}

// These cannot be brought about in the real programs at will. The lines are theirs,
// without what the driver does not read.

var codexHello = []string{
	`{"in":{"id":"$a","method":"initialize","...":true}}`, `{"out":{"id":"$a","result":{"userAgent":"x"}}}`, `{"in":{"method":"initialized","...":true}}`,
	`{"in":{"id":"$b","method":"thread/start","params":{"approvalPolicy":"never","sandbox":"danger-full-access","developerInstructions":"You work for Kami.","cwd":"$_"},"...":true}}`,
	`{"out":{"id":"$b","result":{"thread":{"id":"T"}}}}`,
}

func codexStart(message string) string {
	return `{"in":{"id":"$i` + message + `","method":"turn/start","params":{"threadId":"T","clientUserMessageId":"$` + message + `","input":"$_"},"...":true}}`
}

func codexSteer(message, turn string) string {
	return `{"in":{"id":"$s` + message + `","method":"turn/steer","params":{"threadId":"T","expectedTurnId":"` + turn + `","clientUserMessageId":"$` + message + `","input":"$_"},"...":true}}`
}

func codexReply(message, turn string) string {
	return `{"out":{"id":"$i` + message + `","result":{"turn":{"id":"` + turn + `","status":"inProgress"}}}}`
}

func codexBegins(turn string) string {
	return `{"out":{"method":"turn/started","params":{"threadId":"T","turn":{"id":"` + turn + `","status":"inProgress"}}}}`
}

func codexTakes(message, turn string) string {
	return `{"out":{"method":"item/completed","params":{"threadId":"T","turnId":"` + turn + `","item":{"type":"userMessage","id":"u","clientId":"$` + message + `","content":[]}}}}`
}

func codexSays(text, turn string) string {
	return `{"out":{"method":"item/completed","params":{"threadId":"T","turnId":"` + turn + `","item":{"type":"agentMessage","id":"a","text":"` + text + `"}}}}`
}

func codexEnds(turn, status string) string {
	return `{"out":{"method":"turn/completed","params":{"threadId":"T","turn":{"id":"` + turn + `","status":"` + status + `"}}}}`
}

func TestCodexEventsBeforeTheReply(t *testing.T) {
	t.Parallel()
	k := codexTalk(t, scripted(t, joined(codexHello, codexStart("m1"), codexBegins("A"), codexTakes("m1", "A"), codexSays("Quick.", "A"), codexEnds("A", "completed"), codexReply("m1", "A"),
		codexStart("m2"), codexReply("m2", "B"), codexBegins("B"), codexTakes("m2", "B"), codexEnds("B", "completed"))...)).open()
	k.say("One.")
	k.Until(driver.TurnEnded)
	k.say("Two.")
	k.Until(driver.TurnEnded)
	k.expect("turn.started @t1", "applied m1 @t1", "message Quick. @t1", "turn.ended completed @t1", "turn.started @t2", "applied m2 @t2", "turn.ended completed @t2")
}

func TestCodexRefusedSteerIsTheNextTurn(t *testing.T) {
	t.Parallel()
	refusal := `{"out":{"id":"$sm2","error":{"code":-32600,"message":"no active turn to steer"}}}`
	for name, order := range map[string][]string{"refused first": {refusal, codexEnds("A", "completed")}, "ended first": {codexEnds("A", "completed"), refusal}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// The recording ends with an error if the message comes a second time.
			k := codexTalk(t, scripted(t, joined(codexHello, codexStart("m1"), codexReply("m1", "A"), codexBegins("A"), codexTakes("m1", "A"), codexSteer("m2", "A"), order,
				codexStart("m2"), codexReply("m2", "B"), codexBegins("B"), codexTakes("m2", "B"), codexEnds("B", "completed"))...)).open()
			k.say("One.")
			k.Until(driver.Applied)
			k.say("Two.")
			k.Until(driver.TurnEnded)
			k.Until(driver.TurnEnded)
			k.expect("turn.started @t1", "applied m1 @t1", "turn.ended completed @t1", "turn.started @t2", "applied m2 @t2", "turn.ended completed @t2")
		})
	}
}

// Codex can accept a message and end the turn without it. Its own record decides.
func TestCodexAcceptedSteerThatDidNotArrive(t *testing.T) {
	t.Parallel()
	look := `{"in":{"id":"$look","method":"thread/turns/list","params":"$_","...":true}}`
	before := joined(codexHello, codexStart("m1"), codexReply("m1", "A"), codexBegins("A"), codexTakes("m1", "A"), codexSteer("m2", "A"),
		`{"out":{"id":"$sm2","result":{"turnId":"A"}}}`, codexEnds("A", "completed"), look)
	start := []string{"turn.started @t1", "applied m1 @t1", "turn.ended completed @t1"}
	for name, test := range map[string]struct{ then, want []string }{
		"recorded": {[]string{`{"out":{"id":"$look","result":{"data":[{"id":"A","items":[{"type":"userMessage","clientId":"$m2"}]}]}}}`}, []string{"applied m2 @t1"}},
		"lost": {[]string{`{"out":{"id":"$look","result":{"data":[{"id":"A","items":[]}]}}}`, codexStart("m2"), codexReply("m2", "B"), codexBegins("B"), codexTakes("m2", "B"), codexEnds("B", "completed")},
			[]string{"turn.started @t2", "applied m2 @t2", "turn.ended completed @t2"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := codexTalk(t, scripted(t, joined(before, test.then)...)).open()
			k.say("One.")
			k.Until(driver.Applied)
			second := k.say("Two.")
			k.Find("the second message", func(e driver.Event) bool { return e.Kind == driver.Applied && e.MessageID == second.ID })
			if name == "lost" {
				k.Until(driver.TurnEnded)
			}
			k.expect(append(slices.Clone(start), test.want...)...)
		})
	}
}

func TestCodexLateEventsOfAnOlderTurn(t *testing.T) {
	t.Parallel()
	other := `{"out":{"method":"turn/completed","params":{"threadId":"HELPER","turn":{"id":"B","status":"failed"}}}}`
	k := codexTalk(t, scripted(t, joined(codexHello, codexStart("m1"), codexReply("m1", "A"), codexBegins("A"), codexTakes("m1", "A"), codexEnds("A", "completed"),
		codexStart("m2"), codexReply("m2", "B"), codexBegins("B"), codexTakes("m2", "B"), codexEnds("A", "failed"), codexSays("Old.", "A"), other, codexSays("New.", "B"), codexEnds("B", "completed"))...)).open()
	k.say("One.")
	k.Until(driver.TurnEnded)
	k.say("Two.")
	k.Until(driver.TurnEnded)
	k.expect("turn.started @t1", "applied m1 @t1", "turn.ended completed @t1", "turn.started @t2", "applied m2 @t2", "message New. @t2", "turn.ended completed @t2")
}

func TestCodexUnknownRequestIsAnswered(t *testing.T) {
	t.Parallel()
	k := codexTalk(t, scripted(t, joined(codexHello, codexStart("m1"), codexReply("m1", "A"), codexBegins("A"), codexTakes("m1", "A"),
		`{"out":{"id":"q-7","method":"item/tool/requestUserInput","params":{}}}`, `{"in":{"id":"q-7","error":{"code":-32601,"message":"$_"},"...":true}}`, codexEnds("A", "completed"))...)).open()
	k.say("One.")
	k.Until(driver.TurnEnded)
	k.expect("turn.started @t1", "applied m1 @t1", "turn.ended completed @t1")
}

// Codex refuses an interrupt until it is ready for it.
func TestCodexInterruptIsAskedAgain(t *testing.T) {
	t.Parallel()
	ask := func(id string) string {
		return `{"in":{"id":"$` + id + `","method":"turn/interrupt","params":{"threadId":"T","turnId":"A"},"...":true}}`
	}
	k := codexTalk(t, scripted(t, joined(codexHello, codexStart("m1"), codexReply("m1", "A"), codexBegins("A"), ask("x"), `{"out":{"id":"$x","error":{"code":-32600,"message":"no active turn to interrupt"}}}`,
		ask("y"), codexTakes("m1", "A"), `{"out":{"id":"$y","result":{}}}`, codexEnds("A", "interrupted"))...)).open()
	k.say("One.")
	k.interrupt()
	k.Until(driver.TurnEnded)
	k.expect("turn.started @t1", "applied m1 @t1", "turn.ended cancelled @t1")
}

func TestCodexWillNotStartATurn(t *testing.T) {
	t.Parallel()
	k := codexTalk(t, scripted(t, joined(codexHello, codexStart("m1"), `{"out":{"id":"$im1","error":{"code":-32600,"message":"bad effort"}}}`)...)).open()
	k.say("One.")
	k.Until(driver.TurnEnded)
	k.expect("turn.started @m1", "refused m1 execution_failed", "turn.ended failed execution_failed @m1")
}

var agyHello = []string{
	`{"in":{"id":"$a","method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}},"...":true}}`, `{"out":{"id":"$a","result":{"protocolVersion":1}}}`,
	`{"in":{"id":"$b","method":"session/new","params":{"cwd":"$_","mcpServers":[]},"...":true}}`,
	`{"out":{"id":"$b","result":{"sessionId":"S","configOptions":[{"id":"model","category":"model","currentValue":"one","options":[{"value":"one"},{"value":"two"}]},{"id":"think","category":"thought_level","currentValue":"high","options":[{"value":"low"}]}]}}}`,
}

func agyPrompt(id string) string {
	return `{"in":{"id":"$` + id + `","method":"session/prompt","params":{"sessionId":"S","prompt":"$_"},"...":true}}`
}

func agyAnswers(id, reason string) string {
	return `{"out":{"id":"$` + id + `","result":{"stopReason":"` + reason + `"}}}`
}

func agyRefuses(id, text string) string {
	return `{"out":{"id":"$` + id + `","error":{"code":-32603,"message":"` + text + `"}}}`
}

const agyTool = `{"out":{"method":"session/update","params":{"sessionId":"S","update":{"sessionUpdate":"tool_call","toolCallId":"c","kind":"execute","title":"make","status":"in_progress"}}}}`

func TestAgyModelAndEffort(t *testing.T) {
	t.Parallel()
	set := func(id, option, value string) string {
		return `{"in":{"id":"$` + id + `","method":"session/set_config_option","params":{"sessionId":"S","configId":"` + option + `","value":"` + value + `"},"...":true}}`
	}
	options := `"result":{"configOptions":[{"id":"think","category":"thought_level","currentValue":"high"}]}`
	k := agyTalk(t, scripted(t, joined(agyHello, set("x", "model", "two"), `{"out":{"id":"$x",`+options+`}}`, set("y", "think", "low"), `{"out":{"id":"$y",`+options+`}}`)...))
	k.options.Model, k.options.Effort = "two", "low"
	k.open().expect()

	// Without the effort the work can be done, but not without the model.
	k = agyTalk(t, scripted(t, joined(agyHello, set("y", "think", "low"), agyRefuses("y", "not offered"))...))
	k.options.Effort = "low"
	k.open()
	events := k.close()
	if len(events) == 0 || !slices.ContainsFunc(events, func(e driver.Event) bool { return e.Kind == driver.Notice && e.Text == "not offered" }) {
		t.Errorf("no notice:\n%s", clifixture.Describe(events))
	}
	k = agyTalk(t, scripted(t, joined(agyHello, set("x", "model", "gone"), agyRefuses("x", "Unknown model ID: gone"))...))
	k.options.Model = "gone"
	if _, err := k.start(t.Context(), k.options, time.Hour); codeOf(err) != driver.ModelUnavailable {
		t.Errorf("%v", err)
	}
}

func TestAgySecondRequestFails(t *testing.T) {
	t.Parallel()
	k := agyTalk(t, scripted(t, joined(agyHello, agyPrompt("p"), agyTool, agyPrompt("q"), agyAnswers("p", "end_turn"), agyRefuses("q", "it broke"))...)).open()
	k.say("One.")
	k.Until(driver.ToolStarted)
	k.say("Two.")
	k.Until(driver.TurnEnded)
	k.expect("turn.started @m1", "applied m1 @m1", "tool.started execute: make @m1", "applied m2 @m1", "tool.ended execute: cancelled @m1", "turn.ended failed execution_failed @m1")
}

// While a permission is open agy takes no message, and the message is not lost.
func TestAgyTakesTheMessageLater(t *testing.T) {
	t.Parallel()
	k := agyTalk(t, scripted(t, joined(agyHello, agyPrompt("p"), agyTool, agyPrompt("q"), agyRefuses("q", "the running prompt is waiting for a permission"),
		strings.Replace(agyTool, "tool_call", "tool_call_update", 1), agyPrompt("r"), agyAnswers("p", "end_turn"), agyAnswers("r", "end_turn"))...)).open()
	k.say("One.")
	k.Until(driver.ToolStarted)
	k.say("Two.")
	k.Until(driver.TurnEnded)
	k.expect("turn.started @m1", "applied m1 @m1", "tool.started execute: make @m1", "applied m2 @m1", "tool.ended execute: cancelled @m1", "turn.ended completed @m1")
}

// The answers to two cancelled requests come in any order.
func TestAgyCancelsTwoRequests(t *testing.T) {
	t.Parallel()
	const cancel = `{"in":{"method":"session/cancel","params":{"sessionId":"S"},"...":true}}`
	for name, test := range map[string]struct {
		answers []string
		second  string
	}{
		"in order":                {[]string{agyAnswers("p", "cancelled"), agyAnswers("q", "cancelled")}, "applied m2 @m1"},
		"the second first":        {[]string{agyAnswers("q", "cancelled"), agyAnswers("p", "cancelled")}, "applied m2 @m1"},
		"the second refused":      {[]string{agyRefuses("q", "being cancelled"), agyAnswers("p", "cancelled")}, "refused m2 cancelled"},
		"the second refused last": {[]string{agyAnswers("p", "cancelled"), agyRefuses("q", "being cancelled")}, "refused m2 cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := agyTalk(t, scripted(t, joined(agyHello, agyPrompt("p"), agyTool, agyPrompt("q"), cancel, test.answers, agyPrompt("r"), agyAnswers("r", "end_turn"))...)).open()
			k.say("One.")
			k.Until(driver.ToolStarted)
			k.say("Two.")
			k.say("Three.") // waits behind the second, and is never sent
			k.interrupt()
			k.Until(driver.TurnEnded)
			k.say("Four.")
			k.Until(driver.TurnEnded)
			k.expect("turn.started @m1", "applied m1 @m1", "tool.started execute: make @m1", "refused m3 cancelled", test.second, "tool.ended execute: cancelled @m1",
				"turn.ended cancelled @m1", "turn.started @m4", "applied m4 @m4", "turn.ended completed @m4")
		})
	}
}

// A message is never taken for a command, and a client without a place for Kami's
// instructions gets them with the first message.
func TestAgyText(t *testing.T) {
	t.Parallel()
	text := func(id, want string) string {
		return `{"in":{"id":"$` + id + `","method":"session/prompt","params":{"sessionId":"S","prompt":[{"type":"text","text":"` + want + `"}]},"...":true}}`
	}
	k := agyTalk(t, scripted(t, joined(agyHello, text("p", `You work for Kami.\n\nOne.`), agyAnswers("p", "end_turn"), text("q", `Message:\n /clear`), agyAnswers("q", "end_turn"))...)).open()
	k.say("One.")
	k.Until(driver.TurnEnded)
	k.say(" /clear")
	k.Until(driver.TurnEnded)
	k.close()
}

func TestRPCProcesses(t *testing.T) {
	t.Parallel()
	turn := func(message, turn string) []string {
		return []string{codexStart(message), codexReply(message, turn), codexBegins(turn), codexTakes(message, turn), codexEnds(turn, "completed")}
	}
	again := func(method string) []string {
		return []string{`{"in":{"id":"$a","method":"initialize","...":true}}`, `{"out":{"id":"$a","result":{}}}`, `{"in":{"method":"initialized","...":true}}`,
			`{"in":{"id":"$b","method":"` + method + `","...":true}}`, `{"out":{"id":"$b","result":{"thread":{"id":"T"}}}}`}
	}
	t.Run("rest and come back", func(t *testing.T) {
		t.Parallel()
		k := codexTalk(t, scripted(t, joined(codexHello, turn("m1", "A"))...), scripted(t, joined(again("thread/resume"), turn("m2", "B"))...)).openFor(50 * time.Millisecond)
		k.say("One.")
		k.Until(driver.TurnEnded)
		eventually(t, "the process to be closed", func() bool { return k.done.Load() == 1 })
		k.say("Two.")
		k.Until(driver.TurnEnded)
		k.expect("turn.started @t1", "applied m1 @t1", "turn.ended completed @t1", "turn.started @t2", "applied m2 @t2", "turn.ended completed @t2")
		if k.started.Load() != 2 || k.done.Load() != 2 {
			t.Errorf("%d started, %d done", k.started.Load(), k.done.Load())
		}
	})
	t.Run("a new version", func(t *testing.T) {
		t.Parallel()
		k := codexTalk(t, scripted(t, joined(codexHello, turn("m1", "A"))...), scripted(t, joined(again("thread/resume"), turn("m2", "B"))...)).open()
		k.say("One.")
		k.Until(driver.TurnEnded)
		k.outdated.Store(true)
		k.say("Two.")
		k.Until(driver.TurnEnded)
		k.close()
	})
	t.Run("a crash", func(t *testing.T) {
		t.Parallel()
		k := codexTalk(t, scripted(t, joined(codexHello, codexStart("m1"), codexReply("m1", "A"), codexBegins("A"), codexTakes("m1", "A"), codexSteer("m2", "A"), `{"raw":"{\"half"}`, `{"exit":3}`)...),
			scripted(t, joined(again("thread/resume"), `{"in":{"id":"$l","method":"thread/turns/list","...":true}}`,
				`{"out":{"id":"$l","result":{"data":[{"id":"A","status":"interrupted","completedAt":null,"items":[{"type":"userMessage","clientId":"c-1","content":[{"type":"text","text":"One."}]}]}]}}}`)...)).open()
		k.say("One.")
		k.Until(driver.Applied)
		k.say("Two.")
		events := k.Rest()
		k.names = append(k.names, "A", "t1")
		// What became of the second message is not known, so nothing is said about it.
		k.want(events, "session session", "turn.started @t1", "applied m1 @t1", "turn.ended failed agent_crashed @t1", "exited agent_crashed")
		if err := k.conn.Send(t.Context(), k.message("Three.")); codeOf(err) != driver.Crashed {
			t.Errorf("%v", err)
		}
		turns, err := k.conn.History(t.Context())
		if err != nil || len(turns) != 1 || turns[0].Outcome != "" || turns[0].Messages[0].ID != "c-1" {
			t.Errorf("%+v %v", turns, err)
		}
	})
	t.Run("an unknown session", func(t *testing.T) {
		t.Parallel()
		k := codexTalk(t, scripted(t, joined(again("thread/resume")[:4], `{"out":{"id":"$b","error":{"code":-32600,"message":"no rollout found for thread id T"}}}`)...))
		k.options.SessionID = "T"
		if _, err := k.start(t.Context(), k.options, time.Hour); codeOf(err) != driver.SessionMissing {
			t.Errorf("%v", err)
		}
		k = agyTalk(t, scripted(t, agyHello[0], agyHello[1], `{"in":{"id":"$b","method":"session/load","...":true}}`, `{"out":{"id":"$b","error":{"code":-32002,"message":"Session not found: S"}}}`))
		k.options.SessionID = "S"
		if _, err := k.start(t.Context(), k.options, time.Hour); codeOf(err) != driver.SessionMissing {
			t.Errorf("%v", err)
		}
	})
	t.Run("nobody is signed in", func(t *testing.T) {
		t.Parallel()
		k := agyTalk(t, scripted(t, agyHello[0], agyHello[1], agyHello[2], `{"out":{"id":"$b","error":{"code":-32000,"message":"Authentication required"}}}`))
		if _, err := k.start(t.Context(), k.options, time.Hour); codeOf(err) != driver.SignInNeeded {
			t.Errorf("%v", err)
		}
	})
}

// Session identity is explicit in MCP arguments, even when the CLI filters variables.
func TestRPCTools(t *testing.T) {
	t.Parallel()
	tools := driver.KamiTools("s3cret", "/tmp/agents.sock")
	tools.Command = "/usr/bin/kami"
	k := codexTalk(t, scripted(t, joined(`{"start":{"variables":{"KAMI_SESSION":"s3cret","KAMI_SOCKET":"/tmp/agents.sock"}}}`, codexHello)...))
	programs := &arguments{}
	k.env.Programs, k.options.Tools = programs, tools
	k.open().close()
	want := []string{"-c", `mcp_servers.kami.command="/usr/bin/kami"`, "-c", `mcp_servers.kami.args=["mcp","--session","s3cret"]`, "-c", `mcp_servers.kami.env_vars=["KAMI_SESSION","KAMI_SOCKET"]`, "-c", "mcp_servers.kami.tool_timeout_sec=600", "app-server"}
	if !slices.Equal(programs.all, want) {
		t.Errorf("%q", programs.all)
	}
	hello := slices.Clone(agyHello)
	hello[2] = strings.Replace(hello[2], `"mcpServers":[]`, `"mcpServers":[{"name":"kami","command":"/usr/bin/kami","args":["mcp","--session","s3cret"],"env":[{"name":"KAMI_SESSION","value":"s3cret"},{"name":"KAMI_SOCKET","value":"/tmp/agents.sock"}],"timeoutSeconds":600}]`, 1)
	k = agyTalk(t, scripted(t, hello...))
	k.options.Tools = tools
	k.open().close()
}

func TestCodexQuota(t *testing.T) {
	t.Parallel()
	read := func(result string) driver.Environment {
		return clifixture.Environment(t, scripted(t, `{"in":{"id":1,"method":"initialize","...":true}}`, `{"out":{"id":1,"result":{}}}`, `{"in":{"method":"initialized","...":true}}`,
			`{"in":{"id":2,"method":"account/rateLimits/read","...":true}}`, `{"out":{"id":2,`+result+`}}`))
	}
	// Some plans have only one window.
	quota, err := driver.Codex{}.Quota(t.Context(), read(`"result":{"ordinaryUsageAllowed":null,"rateLimits":{"limitId":"codex","planType":"plus","primary":{"usedPercent":100,"windowDurationMins":10080,"resetsAt":1798189199},"secondary":null}}`))
	if err != nil || !quota.Known || !quota.Blocked || quota.Plan != "plus" || len(quota.Windows) != 1 || quota.Windows[0].Name != "weekly" || quota.Windows[0].ResetsAt.Unix() != 1798189199 {
		t.Errorf("%+v %v", quota, err)
	}
	// The limit of a single model does not block the account.
	quota, err = driver.Codex{}.Quota(t.Context(), read(`"result":{"ordinaryUsageAllowed":true,"rateLimits":{"limitId":"codex","primary":{"usedPercent":5,"windowDurationMins":300}},"rateLimitsByLimitId":{"codex":{"limitId":"codex"},"x":{"limitId":"x","limitName":"Astra","primary":{"usedPercent":100,"windowDurationMins":300}}}}`))
	if err != nil || quota.Blocked || len(quota.Windows) != 2 || quota.Windows[1].Name != "5h Astra" || quota.Windows[0].Partial || !quota.Windows[1].Partial {
		t.Errorf("%+v %v", quota, err)
	}
	if _, err = (driver.Codex{}).Quota(t.Context(), read(`"error":{"code":-32600,"message":"codex account authentication required to read rate limits"}`)); codeOf(err) != driver.SignInNeeded {
		t.Errorf("%v", err)
	}
}

// During a turn Codex tells of one meter, and names what was reached also for that of a single model.
func TestCodexTellsOfOneLimit(t *testing.T) {
	t.Parallel()
	recording, err := os.ReadFile(codexRecording("quota.1"))
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct{ id, label, used, reached, want string }{
		"a model": {`"codex_astra"`, `"Astra"`, "100", `"rate_limit_reached"`, "quota 5h Astra=100% weekly Astra=40% blocked=false @t1"},
		"credits": {`"codex"`, "null", "50", `"workspace_member_credits_depleted"`, "quota 5h=50% weekly=40% blocked=true @t1"},
	} {
		t.Run(name, func(t *testing.T) {
			told := strings.NewReplacer(`"limitId":"codex"`, `"limitId":`+test.id, `"limitName":null`, `"limitName":`+test.label,
				`"usedPercent":100`, `"usedPercent":`+test.used, `"rateLimitReachedType":null`, `"rateLimitReachedType":`+test.reached).Replace(string(recording))
			k := codexTalk(t, scripted(t, strings.TrimSpace(told))).open()
			k.say("Hello.")
			k.Until(driver.TurnEnded)
			k.expect("turn.started @t1", "applied m1 @t1", test.want, "turn.ended failed quota_exceeded @t1")
		})
	}
}

func TestAgyModels(t *testing.T) {
	t.Parallel()
	set := func(id, value, efforts string) []string {
		return []string{`{"in":{"id":` + id + `,"method":"session/set_config_option","params":{"sessionId":"S","configId":"model","value":"` + value + `"},"...":true}}`,
			`{"out":{"id":` + id + `,"result":{"configOptions":[{"id":"thought_level","category":"thought_level","options":[` + efforts + `]}]}}}`}
	}
	env := clifixture.Environment(t, scripted(t, joined(agyHello, set("3", "one", `{"value":"low"},{"value":"high"}`), set("4", "two", ""))...))
	models, err := driver.ACP{}.Models(t.Context(), env)
	if err != nil || len(models) != 2 || !models[0].Default || !slices.Equal(models[0].Efforts, []string{"low", "high"}) || models[1].ID != "two" || len(models[1].Efforts) != 0 {
		t.Errorf("%+v %v", models, err)
	}
}

func TestCodexSignedOut(t *testing.T) {
	t.Parallel()
	k := codexTalk(t, codexRecording("signed-out.1")).open()
	k.say("Hello.")
	if end := k.Until(driver.TurnEnded); end.Outcome != driver.Failed || end.Failure == nil || end.Failure.Code != driver.SignInNeeded {
		t.Errorf("the end is %+v", end)
	}
	k.close()
}
