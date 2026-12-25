package cliagents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// recordVariable names the folder for new recordings. TestRecordClaude drives the real
// Claude Code against a played model and writes down what both sides say. It needs
// nobody's account:
//
//	KAMI_RECORD_CLAUDE=/tmp/claude KAMI_REAL_CLIS=claude=2.1.358 cliagents.test -test.run TestRecordClaude
//
// Then copy the files to internal/cliagents/driver/testdata/claude.
const recordVariable = "KAMI_RECORD_CLAUDE"

// recorder is a session with the real Claude, whose processes are all recorded.
type recorder struct {
	*testing.T
	name, folder string
	env          driver.Environment
	account      string
	processes    int
	paths        []string
	conn         driver.Conn
	*clifixture.Listener
}

func (r *recorder) process(context.Context) (driver.Lease, error) {
	r.processes++
	env := r.env
	path := filepath.Join(r.folder, fmt.Sprintf("%s.%d.raw", r.name, r.processes))
	r.paths = append(r.paths, path)
	env.Variables = append(slices.Clone(env.Variables), clifixture.RecordVariable+"="+path)
	return driver.Lease{Environment: env}, nil
}

func (r *recorder) open(session string) {
	r.Helper()
	conn, err := driver.Claude{}.Open(r.Context(), driver.Options{Process: r.process, SessionID: session, Workspace: r.env.Files, Context: "You work for Kami."})
	must(r.T, err)
	r.conn, r.Listener = conn, clifixture.Listen(r.T, conn)
}

func (r *recorder) send(text string) string {
	r.Helper()
	id := uuid.NewString()
	must(r.T, r.conn.Send(r.Context(), driver.Message{ID: id, Text: text}))
	return id
}

func (r *recorder) close() {
	r.Helper()
	must(r.T, r.conn.Close())
	r.Rest()
}

const usedUp = "1798189199"

// subscription are headers of an account whose 5 hours are used up.
var subscription = map[string]string{
	"anthropic-ratelimit-unified-status": "rejected", "anthropic-ratelimit-unified-reset": usedUp, "anthropic-ratelimit-unified-representative-claim": "five_hour",
	"anthropic-ratelimit-unified-5h-status": "rejected", "anthropic-ratelimit-unified-5h-reset": usedUp, "anthropic-ratelimit-unified-5h-utilization": "1.0",
	"anthropic-ratelimit-unified-7d-status": "allowed", "anthropic-ratelimit-unified-7d-reset": usedUp, "anthropic-ratelimit-unified-7d-utilization": "0.4",
	"anthropic-ratelimit-unified-overage-status": "rejected", "anthropic-ratelimit-unified-overage-disabled-reason": "org_level_disabled",
}

func TestRecordClaude(t *testing.T) {
	folder := os.Getenv(recordVariable)
	if folder == "" {
		t.Skip("set " + recordVariable + " and " + realVariable)
	}
	must(t, os.MkdirAll(folder, 0o700))
	spec, err := SpecOf(Claude)
	must(t, err)
	program, err := spec.Program(Folders{hostData}.Install(Claude, realVersions(t)[Claude]), "arm64")
	must(t, err)
	self, err := os.Executable()
	must(t, err)
	key, plan := "ANTHROPIC_API_KEY=scripted", "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-scripted"
	hurry := "CLAUDE_CODE_MAX_RETRIES=1"
	opened := func(r *recorder) { r.open("") }
	for name, scene := range map[string]struct {
		login  []string
		answer func(question) reply
		play   func(*recorder)
	}{
		"plain": {[]string{key}, inTurn(reply{text: "Hello from the model.", pieces: 3}), func(r *recorder) {
			opened(r)
			r.send("Say hello.")
			r.Until(driver.TurnEnded)
		}},
		"tool": {[]string{key}, inTurn(bash("echo one; echo two >&2"), bash("exit 3")), func(r *recorder) {
			opened(r)
			r.send("Run it.")
			r.Until(driver.TurnEnded)
		}},
		"steer": {[]string{key}, inTurn(bash("sleep 1")), func(r *recorder) {
			opened(r)
			r.send("Run it.")
			r.Until(driver.ToolStarted)
			r.send("Also this.")
			r.send("And this.")
			r.Until(driver.TurnEnded)
		}},
		"late": {[]string{key}, inTurn(reply{text: "First.", pieces: 2, pause: 100 * time.Millisecond}), func(r *recorder) {
			opened(r)
			r.send("One.")
			r.Until(driver.Text)
			r.send("Two.")
			r.send("Three.")
			r.Until(driver.TurnEnded)
			r.Until(driver.TurnEnded)
		}},
		"interrupt": {[]string{key}, inTurn(bash("sleep 60")), func(r *recorder) {
			opened(r)
			r.send("Run it.")
			r.Until(driver.ToolStarted)
			r.send("Never mind.")
			time.Sleep(200 * time.Millisecond)
			must(r.T, r.conn.Interrupt(r.Context()))
			r.Until(driver.TurnEnded)
			r.send("Go on.")
			r.Until(driver.TurnEnded)
		}},
		"quota": {[]string{plan}, inTurn(reply{status: 429, kind: "rate_limit_error", text: "limit", header: subscription}), func(r *recorder) {
			opened(r)
			r.send("Hello.")
			r.Until(driver.TurnEnded)
		}},
		"signed-out": {nil, inTurn(), func(r *recorder) {
			opened(r)
			r.send("Hello.")
			r.Until(driver.TurnEnded)
		}},
		"network": {[]string{key, hurry, "ANTHROPIC_BASE_URL=http://127.0.0.1:9"}, inTurn(), func(r *recorder) {
			opened(r)
			r.send("Hello.")
			r.Until(driver.TurnEnded)
		}},
		"no-model": {[]string{key, hurry}, func(question) reply { return reply{status: 404, kind: "not_found_error", text: "model: scripted"} }, func(r *recorder) {
			opened(r)
			r.send("Hello.")
			r.Until(driver.TurnEnded)
		}},
		"resume": {[]string{key}, inTurn(reply{text: "Noted."}, reply{text: "It was seven."}), func(r *recorder) {
			opened(r)
			r.send("Remember seven.")
			r.Until(driver.TurnEnded)
			r.close()
			r.open(r.conn.SessionID())
			r.send("What was it?")
			r.Until(driver.TurnEnded)
		}},
		"background": {[]string{key}, inTurn(inBackground("sleep 1; echo built"), reply{text: "It is building."}, reply{text: "It is built."}), func(r *recorder) {
			opened(r)
			r.send("Build it.")
			r.Until(driver.TurnEnded)
			r.Until(driver.TurnEnded)
		}},
		"helper": {[]string{key}, inTurn(reply{tool: "Task", input: object{"description": "Look around", "prompt": "Look.", "subagent_type": "general-purpose"}},
			reply{text: "A helper looks around.", wait: 300 * time.Millisecond}), func(r *recorder) {
			opened(r)
			r.send("Use a helper.")
			r.Until(driver.TurnEnded)
			r.Until(driver.TurnEnded)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			model := playModel(t, scene.answer)
			account, home := t.TempDir(), t.TempDir()
			r := &recorder{T: t, name: name, folder: folder, account: account}
			variables := variableList{}
			variables.set("PATH=/usr/local/bin:/usr/bin:/bin", "HOME="+home, "TMPDIR="+home, "SHELL=/bin/bash", "ANTHROPIC_BASE_URL="+model.address,
				spec.Private+"="+account, driver.SessionVariable+"=record-"+uuid.NewString(), clifixture.ProgramVariable+"="+program)
			variables.set(spec.Variables...)
			variables.set(scene.login...)
			r.env = driver.Environment{Binary: self, Variables: variables, Private: account, Files: t.TempDir(), Tools: t.TempDir(), Programs: clifixture.Unconfined{}}
			scene.play(r)
			r.close()
			session := r.conn.SessionID()
			fmt.Println("===", name)
			fmt.Print(r)
			for number, path := range r.paths {
				tidyRecording(t, path, filepath.Join(folder, fmt.Sprintf("%s.%d.jsonl", name, number+1)), r)
			}
			record, err := filepath.Glob(account + "/projects/*/" + session + ".jsonl")
			must(t, err)
			if len(record) == 1 {
				tidyRecord(t, record[0], filepath.Join(folder, name+".record.jsonl"), r)
			}
		})
	}
}

// Parts of the lines that say nothing about the talk, and would make the files large.
var noise = []string{"commands", "agents", "skills", "plugins", "slash_commands", "terminal_slash_commands", "tools", "available_output_styles", "user_output_styles_dir",
	"account", "pid", "memory_paths", "subagent_stats", "modelUsage", "model_usage_since_last_result", "rendered", "wire_tool_inputs", "wireToolInputs", "capabilities", "betas"}

func withoutNoise(value any) any {
	switch value := value.(type) {
	case map[string]any:
		for name := range value {
			if slices.Contains(noise, name) {
				delete(value, name)
				continue
			}
			value[name] = withoutNoise(value[name])
		}
	case []any:
		for index := range value {
			value[index] = withoutNoise(value[index])
		}
	}
	return value
}

func eachLine(t *testing.T, path string, use func([]byte)) {
	t.Helper()
	file, err := os.Open(path)
	must(t, err)
	defer file.Close()
	lines := bufio.NewReader(file)
	for {
		line, err := lines.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			use(line)
		}
		if err != nil {
			return
		}
	}
}

func write(t *testing.T, path string, value any) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	must(t, err)
	defer file.Close()
	encoder := json.NewEncoder(file)
	encoder.SetEscapeHTML(false)
	must(t, encoder.Encode(value))
}

// tidyRecording puts names in place of what differs each time.
func tidyRecording(t *testing.T, from, to string, r *recorder) {
	t.Helper()
	_ = os.Remove(to)
	names := []string{} // pairs of a value and its name
	counts := map[string]int{}
	name := func(value, kind string) {
		if value != "" && !slices.Contains(names, value) {
			counts[kind]++
			names = append(names, value, fmt.Sprintf("$%s%d", kind, counts[kind]))
		}
	}
	name(r.env.Files, "folder")
	eachLine(t, from, func(line []byte) {
		var step struct {
			Start struct{ Arguments []string }
			In    struct {
				UUID    string
				Request string `json:"request_id"`
			}
		}
		_ = json.Unmarshal(line, &step)
		for index, argument := range step.Start.Arguments {
			if index > 0 && (step.Start.Arguments[index-1] == "--session-id" || step.Start.Arguments[index-1] == "--resume") {
				name(argument, "session")
			}
			if index > 0 && step.Start.Arguments[index-1] == "--append-system-prompt-file" {
				name(argument, "instructions")
			}
		}
		name(step.In.UUID, "message")
		name(step.In.Request, "request")
	})
	replacer := strings.NewReplacer(names...)
	account := strings.NewReplacer(r.account, "/account", r.env.Variable("HOME"), "/home")
	eachLine(t, from, func(line []byte) {
		var step map[string]any
		must(t, json.Unmarshal([]byte(account.Replace(replacer.Replace(string(line)))), &step))
		write(t, to, withoutNoise(step))
	})
	must(t, os.Remove(from))
}

// tidyRecord keeps the lines of Claude's own record that say what happened.
func tidyRecord(t *testing.T, from, to string, r *recorder) {
	t.Helper()
	_ = os.Remove(to)
	account := strings.NewReplacer(r.account, "/account", r.env.Variable("HOME"), "/home", r.env.Files, "/work")
	eachLine(t, from, func(line []byte) {
		var row map[string]any
		must(t, json.Unmarshal([]byte(account.Replace(string(line))), &row))
		kind := row["type"]
		attachment, _ := row["attachment"].(map[string]any)
		if kind == "user" || kind == "assistant" || kind == "queue-operation" || kind == "attachment" && attachment["type"] == "queued_command" {
			write(t, to, withoutNoise(row))
		}
	})
}
