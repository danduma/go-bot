package driver_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// recordRPCVariable names the folder for new recordings. TestRecordRPC drives the real
// Codex and agy, as found on PATH, against a played model on this computer, and writes
// down what both sides say. It uses empty homes and nobody's account:
//
//	KAMI_RECORD_RPC=/tmp/rpc go test ./internal/cliagents/driver -run TestRecordRPC
//
// Then copy its folders codex and agy to testdata.
const recordRPCVariable = "KAMI_RECORD_RPC"

// played is one answer of the model.
type played struct {
	text    string
	command string // to run
	yields  int    // milliseconds after which the command goes on in the background
	delay   time.Duration
	slow    time.Duration // between words
	status  int
	body    string
	headers map[string]string
}

type playedModel struct {
	address string
	mu      sync.Mutex
	answers []played
	count   int
}

func playModel(t *testing.T, answers ...played) *playedModel {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &playedModel{address: "http://" + listener.Addr().String(), answers: answers}
	server := &http.Server{Handler: m}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return m
}

func (m *playedModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	google := strings.Contains(r.URL.Path, ":streamGenerateContent")
	if !google && !strings.HasSuffix(r.URL.Path, "/responses") || r.Method != http.MethodPost {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"models":[],"totalTokens":10}`)
		return
	}
	m.mu.Lock()
	m.count++
	answer, number := played{text: "The work is done."}, m.count
	var request struct{ Tools []any }
	_ = json.Unmarshal(body, &request)
	if len(m.answers) > 0 && len(request.Tools) > 0 { // Without tools it is asked for a title.
		answer, m.answers = m.answers[0], m.answers[1:]
	}
	m.mu.Unlock()
	time.Sleep(answer.delay)
	for name, value := range answer.headers {
		w.Header().Set(name, value)
	}
	if answer.status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.status)
		_, _ = io.WriteString(w, answer.body)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(event fields) {
		if kind, ok := event["type"]; ok {
			fmt.Fprintf(w, "event: %s\n", kind)
		}
		data, _ := json.Marshal(event)
		fmt.Fprintf(w, "data: %s\n\n", data)
		_ = http.NewResponseController(w).Flush()
	}
	if google {
		answer.asGoogle(send)
	} else {
		answer.asOpenAI(send, number)
	}
}

func (a played) words(each func(string, bool)) {
	words := strings.SplitAfter(a.text, " ")
	for index, word := range words {
		each(word, index == len(words)-1)
		time.Sleep(a.slow)
	}
}

func (a played) asGoogle(send func(fields)) {
	usage := fields{"promptTokenCount": 100, "cachedContentTokenCount": 40, "candidatesTokenCount": 5, "totalTokenCount": 105}
	if a.command != "" {
		call := fields{"name": "run_command", "args": fields{"CommandLine": a.command, "WaitMsBeforeAsync": a.yields, "toolSummary": "work"}}
		send(fields{"candidates": []any{fields{"index": 0, "finishReason": "STOP", "content": fields{"role": "model", "parts": []any{fields{"functionCall": call}}}}}, "usageMetadata": usage})
		return
	}
	a.words(func(word string, last bool) {
		candidate := fields{"index": 0, "content": fields{"role": "model", "parts": []any{fields{"text": word}}}}
		if last {
			candidate["finishReason"] = "STOP"
		}
		send(fields{"candidates": []any{candidate}, "usageMetadata": usage})
	})
}

func (a played) asOpenAI(send func(fields), number int) {
	response, message := fmt.Sprint("resp_", number), fmt.Sprint("msg_", number)
	send(fields{"type": "response.created", "response": fields{"id": response}})
	if a.command != "" {
		arguments, _ := json.Marshal(fields{"cmd": a.command, "yield_time_ms": a.yields})
		send(fields{"type": "response.output_item.done", "output_index": 0, "item": fields{"type": "function_call", "id": fmt.Sprint("fc_", number),
			"call_id": fmt.Sprint("call_", number), "name": "exec_command", "arguments": string(arguments)}})
	} else {
		item := fields{"type": "message", "role": "assistant", "id": message, "content": []any{}}
		send(fields{"type": "response.output_item.added", "output_index": 0, "item": item})
		a.words(func(word string, _ bool) {
			send(fields{"type": "response.output_text.delta", "item_id": message, "output_index": 0, "content_index": 0, "delta": word})
		})
		item["content"] = []any{fields{"type": "output_text", "text": a.text}}
		send(fields{"type": "response.output_item.done", "output_index": 0, "item": item})
	}
	send(fields{"type": "response.completed", "response": fields{"id": response, "usage": fields{"input_tokens": 100, "input_tokens_details": fields{"cached_tokens": 40},
		"output_tokens": 5, "output_tokens_details": fields{"reasoning_tokens": 0}, "total_tokens": 105}}})
}

// rpcRecorder is a session with a real CLI, whose processes are all recorded.
type rpcRecorder struct {
	*testing.T
	cli, name, folder string
	env               driver.Environment
	work              string
	paths, messages   []string
	conn              driver.Conn
	*clifixture.Listener
}

func newRPCRecorder(t *testing.T, folder, cli, name string, model *playedModel) *rpcRecorder {
	t.Helper()
	program, err := exec.LookPath(cli)
	if err != nil {
		t.Skip(cli + " is not installed")
	}
	r := &rpcRecorder{T: t, cli: cli, name: name, folder: filepath.Join(folder, cli), work: t.TempDir()}
	if err := os.MkdirAll(r.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	r.env = clifixture.Environment(t, "none", clifixture.ProgramVariable+"="+program)
	r.env.Variables = slices.DeleteFunc(r.env.Variables, func(entry string) bool { return strings.HasPrefix(entry, clifixture.RecordingVariable+"=") })
	if cli == "codex" {
		r.env.Variables = append(r.env.Variables, "CODEX_HOME="+r.env.Private)
		r.env.Arguments = []string{"-c", `model_provider="played"`, "-c", `model="gpt-5.4"`, "-c", "allow_login_shell=false",
			"-c", `model_providers.played={name="played",base_url="` + model.address + `/v1",wire_api="responses",request_max_retries=0,stream_max_retries=1}`}
		return r
	}
	r.env.Variables = append(r.env.Variables, "AGY_CLI_DISABLE_AUTO_UPDATE=1", "GOOGLE_GEMINI_BASE_URL="+model.address, "GEMINI_API_KEY=played")
	if name == "steer" || name == "interrupt" {
		// Otherwise it is chance whether a permission or the test comes first.
		r.env.Arguments = []string{"--dangerously-skip-permissions"}
	}
	// The choice of a key instead of an account lasts in the home.
	choose := exec.Command(program, "acp")
	choose.Env = r.env.Variables
	choose.Dir = r.work
	input, _ := choose.StdinPipe()
	output, _ := choose.StdoutPipe()
	if err := choose.Start(); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(input, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`+"\n"+
		`{"jsonrpc":"2.0","id":2,"method":"authenticate","params":{"methodId":"gemini-api-key"}}`+"\n")
	lines := bufio.NewScanner(output)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() && !strings.Contains(lines.Text(), `"id":2`) {
	}
	_ = input.Close()
	_ = choose.Wait()
	return r
}

func (r *rpcRecorder) open(session string) {
	r.Helper()
	options := driver.Options{SessionID: session, Workspace: r.work, Context: "You work for Kami.", Process: func(context.Context) (driver.Lease, error) {
		env := r.env
		path := filepath.Join(r.T.TempDir(), "raw")
		r.paths = append(r.paths, path)
		env.Variables = append(slices.Clone(env.Variables), clifixture.RecordVariable+"="+path)
		return driver.Lease{Environment: env}, nil
	}}
	open := driver.OpenCodex
	if r.cli == "agy" {
		open = driver.OpenACP
	}
	conn, err := open(r.Context(), options, time.Hour)
	if err != nil {
		r.Fatal(err)
	}
	r.conn, r.Listener = conn, clifixture.Listen(r.T, conn)
}

func (r *rpcRecorder) send(text string) {
	r.Helper()
	id := uuid.NewString()
	r.messages = append(r.messages, id)
	if err := r.conn.Send(r.Context(), driver.Message{ID: id, Text: text}); err != nil {
		r.Fatal(err)
	}
}

func (r *rpcRecorder) close() {
	r.Helper()
	if err := r.conn.Close(); err != nil {
		r.Error(err)
	}
	r.Logf("%s %s\n%s", r.cli, r.name, clifixture.Describe(r.Rest()))
}

// left are lines that say nothing about a conversation, and some of this computer.
var left = []string{"available_commands_update", "remoteControl/", "thread/started", "thread/settings/", "thread/readState/", "thread/status/", "skills/", "app/list", "fs/changed",
	"deprecationNotice", "thread/goal/", "Model metadata"}

// save writes the recordings with names in place of what differs each time.
func (r *rpcRecorder) save() {
	r.Helper()
	home, _ := filepath.EvalSymlinks(r.env.Private)
	work, _ := filepath.EvalSymlinks(r.work)
	names := []string{home, "/account", work, "$cwd", r.env.Private, "/account", r.work, "$cwd"}
	for index, id := range r.messages {
		names = append(names, id, fmt.Sprintf("$m%d", index+1))
	}
	rename := strings.NewReplacer(names...)
	for index, path := range r.paths {
		data, err := os.ReadFile(path)
		if err != nil {
			r.Fatal(err)
		}
		var out bytes.Buffer
		for line := range strings.Lines(string(data)) {
			var step fields
			if err := json.Unmarshal([]byte(rename.Replace(line)), &step); err != nil {
				r.Fatal(err)
			}
			if step["start"] != nil || step["err"] != nil || step["exit"] != nil || step["out"] != nil && slices.ContainsFunc(left, func(word string) bool { return strings.Contains(line, word) }) {
				continue
			}
			if after, ok := step["after"].(float64); ok {
				step["after"] = min(after, 20)
			}
			if out, ok := step["out"].(fields); ok {
				delete(out, "emittedAtMs")
				if result, ok := out["result"].(fields); ok {
					delete(result, "models") // The options say the same.
				}
			}
			encoder := json.NewEncoder(&out)
			encoder.SetEscapeHTML(false)
			_ = encoder.Encode(step)
		}
		if err := os.WriteFile(filepath.Join(r.folder, fmt.Sprintf("%s.%d.jsonl", r.name, index+1)), out.Bytes(), 0o600); err != nil {
			r.Fatal(err)
		}
	}
}

func TestRecordRPC(t *testing.T) {
	folder := os.Getenv(recordRPCVariable)
	if folder == "" {
		t.Skip("set " + recordRPCVariable)
	}
	end := func(r *rpcRecorder) { r.Until(driver.TurnEnded) }
	usedUp := map[string]string{"x-codex-primary-used-percent": "100", "x-codex-primary-window-minutes": "300", "x-codex-primary-reset-at": "1798189199",
		"x-codex-secondary-used-percent": "40", "x-codex-secondary-window-minutes": "10080", "x-codex-secondary-reset-at": "1798189199"}
	for name, scene := range map[string]struct {
		only    string // one CLI
		answers []played
		play    func(*rpcRecorder)
	}{
		"plain": {"", []played{{text: "Hello from the model."}}, func(r *rpcRecorder) { r.send("Say hello."); end(r) }},
		"tool":  {"", []played{{command: "echo one", yields: 9000}, {command: "exit 3", yields: 9000}}, func(r *rpcRecorder) { r.send("Run it."); end(r) }},
		"steer": {"", []played{{command: "sleep 1", yields: 9000}}, func(r *rpcRecorder) {
			r.send("Run it.")
			r.Until(driver.ToolStarted)
			r.send("Also this.")
			r.send("And this.")
			end(r)
		}},
		"interrupt": {"", []played{{command: "sleep 60", yields: 30000}}, func(r *rpcRecorder) {
			r.send("Run it.")
			r.Until(driver.ToolStarted)
			time.Sleep(300 * time.Millisecond)
			r.send("Never mind.")
			_ = r.conn.Interrupt(r.Context())
			end(r)
			r.send("Go on.")
			end(r)
		}},
		"early": {"", []played{{text: "slow", delay: 2 * time.Second}}, func(r *rpcRecorder) { // interrupted before it began
			r.send("Run it.")
			_ = r.conn.Interrupt(r.Context())
			end(r)
		}},
		"background": {"", []played{{command: "sleep 2; echo built", yields: 300}, {text: "It is building."}, {text: "It is built."}}, func(r *rpcRecorder) {
			r.send("Build it.")
			end(r)
			if r.cli == "codex" {
				r.Find("the end of the command", func(e driver.Event) bool { return e.Kind == driver.Background && e.Running == 0 })
			}
		}},
		"resume": {"", []played{{text: "Noted."}, {text: "It was seven."}}, func(r *rpcRecorder) {
			r.send("Remember seven.")
			end(r)
			r.close()
			r.open(r.conn.SessionID())
			if turns, err := r.conn.History(r.Context()); err != nil || len(turns) != 1 {
				r.Errorf("%+v %v", turns, err)
			}
			r.send("What was it?")
			end(r)
		}},
		"quota": {"codex", []played{{status: 429, body: `{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","plan_type":"plus","resets_at":1798189199}}`, headers: usedUp}},
			func(r *rpcRecorder) { r.send("Hello."); end(r) }},
		"retry":      {"codex", []played{{status: 500, body: "{}"}, {status: 500, body: "{}"}}, func(r *rpcRecorder) { r.send("Hello."); end(r) }},
		"signed-out": {"", []played{{status: 401, body: `{"error":{"code":401,"message":"bad key","status":"UNAUTHENTICATED"}}`}, {status: 401, body: `{"error":{"message":"bad key"}}`}}, func(r *rpcRecorder) { r.send("Hello."); end(r) }},
	} {
		for _, cli := range []string{"codex", "agy"} {
			if scene.only != "" && scene.only != cli {
				continue
			}
			t.Run(cli+"/"+name, func(t *testing.T) {
				t.Parallel()
				r := newRPCRecorder(t, folder, cli, name, playModel(t, scene.answers...))
				r.open("")
				scene.play(r)
				r.close()
				r.save()
			})
		}
	}
}
