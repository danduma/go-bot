package cliagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

type protocolBackend struct {
	*fixtureBackend
	cli  cliagents.CLI
	path string
}

func (b *protocolBackend) Pick(context.Context, cliagents.Request) (cliagents.Picked, error) {
	return cliagents.Picked{Account: cliagents.Account{ID: "fixture", CLI: b.cli, Enabled: true}, Model: map[cliagents.CLI]string{cliagents.OpenCode: "played/played"}[b.cli]}, nil
}
func (b *protocolBackend) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	env := clifixture.Environment(b.t, b.path)
	var d driver.Driver
	switch b.cli {
	case cliagents.Claude:
		d = driver.Claude{}
	case cliagents.Agy:
		d = driver.ACP{}
	case cliagents.OpenCode:
		d = driver.OpenCode{}
		variables := []string{}
		for _, entry := range env.Variables {
			if !strings.HasPrefix(entry, clifixture.RecordingVariable+"=") {
				variables = append(variables, entry)
			}
		}
		env.Variables = append(variables, "KAMI_CLI8_HTTP_RECORDING="+b.path, "OPENCODE_SERVER_PASSWORD=fixture-password")
		env.Arguments = []string{"-test.run=^TestRecordedOpenCodeBridgeProcess$", "--"}
	}
	conn, err := d.Open(ctx, driver.Options{SessionID: o.SessionID, Workspace: o.Workspace, Context: o.Context, Model: o.Picked.Model, Process: func(context.Context) (driver.Lease, error) { return driver.Lease{Environment: env}, nil }})
	if err != nil {
		return nil, err
	}
	if b.cli == cliagents.Claude {
		conn = &claudeRecordFixture{Conn: conn, private: env.Private}
	}
	return &cliagents.Connection{Conn: conn, Completed: func() error { return nil }}, nil
}

// The JSON-lines player repeats Claude's wire protocol; this small file writer
// supplies the matching on-disk user row that the real CLI writes on delivery.
type claudeRecordFixture struct {
	driver.Conn
	private string
}

func (c *claudeRecordFixture) Send(ctx context.Context, m driver.Message) error {
	folder := filepath.Join(c.private, "projects", "-work")
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	row, _ := json.Marshal(map[string]any{"type": "user", "uuid": m.ID, "sessionId": c.SessionID(), "message": map[string]any{"content": m.Text}})
	if err := os.WriteFile(filepath.Join(folder, c.SessionID()+".jsonl"), append(row, '\n'), 0600); err != nil {
		return err
	}
	return c.Conn.Send(ctx, m)
}
func TestRecordedProtocolsThroughEngineBridge(t *testing.T) {
	for _, cli := range []cliagents.CLI{cliagents.Claude, cliagents.Agy, cliagents.OpenCode} {
		t.Run(string(cli), func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "cliagents", "driver", "testdata", string(cli), "plain.1.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			source := "Say hello."
			if cli == cliagents.OpenCode {
				source = "Hello."
			}
			encoded, _ := json.Marshal(renderText(input(source)))
			literal, _ := json.Marshal(source)
			data = []byte(strings.ReplaceAll(string(data), string(literal), string(encoded)))
			// The server records transport IDs while the bridge generates fresh UUIDs.
			if cli == cliagents.OpenCode {
				data = []byte(strings.ReplaceAll(string(data), "msg_00000000-0000-4000-8000-000000000001", "$message"))
			}
			path := filepath.Join(t.TempDir(), "plain.jsonl")
			if err = os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			backend := &protocolBackend{fixtureBackend: &fixtureBackend{t: t}, cli: cli, path: path}
			e, err := Open(t.Context(), Options{Root: t.TempDir(), Backend: backend})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = e.Close(context.Background()) })
			s, err := e.Create(t.Context(), enginebridge.SessionOptions{Workspace: t.TempDir(), Context: enginebridge.SessionContext{Text: "You work for Kami."}})
			if err != nil {
				t.Fatal(err)
			}
			r, err := s.Submit(t.Context(), input(source))
			if err != nil {
				t.Fatal(err)
			}
			if st := await(t, s, r); st.Execution != "completed" {
				t.Fatal(st)
			}
			out, err := s.Result(t.Context(), r)
			if err != nil || out.ID == "" || len(out.Content) == 0 || out.Content[0].Text != "Hello from the model." {
				t.Fatal(out, err)
			}
		})
	}
}

// OpenCode speaks HTTP rather than JSON lines. Replay its existing, recorded
// requests and SSE events in a real child process, as the driver fixtures do.
type httpRecordingStep struct {
	Method, Path        string
	Body, Answer, Event json.RawMessage
	Status              int
}
type httpRecording struct {
	mu      sync.Mutex
	changed *sync.Cond
	steps   []httpRecordingStep
	used    []bool
	stream  chan []byte
	message string
}

func TestRecordedOpenCodeBridgeProcess(t *testing.T) {
	path := os.Getenv("KAMI_CLI8_HTTP_RECORDING")
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(clifixture.Mismatch)
	}
	replay := &httpRecording{}
	replay.changed = sync.NewCond(&replay.mu)
	for line := range strings.Lines(string(data)) {
		var step httpRecordingStep
		if err = json.Unmarshal([]byte(line), &step); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(clifixture.Mismatch)
		}
		replay.steps = append(replay.steps, step)
	}
	replay.used = make([]bool, len(replay.steps))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(clifixture.Mismatch)
	}
	go replay.play()
	fmt.Println("server listening on http://" + listener.Addr().String())
	err = http.Serve(listener, replay)
	fmt.Fprintln(os.Stderr, err)
	os.Exit(clifixture.Mismatch)
}
func (r *httpRecording) play() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, step := range r.steps {
		if step.Event != nil {
			for r.stream == nil {
				r.changed.Wait()
			}
			r.stream <- []byte(strings.ReplaceAll(string(step.Event), "$message", r.message))
		} else if step.Method != "GET" {
			for !r.used[i] {
				r.changed.Wait()
			}
		}
	}
}
func (r *httpRecording) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	if name, password, _ := request.BasicAuth(); name != "opencode" || password != os.Getenv("OPENCODE_SERVER_PASSWORD") {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	if request.URL.Path == "/api/event" {
		r.mu.Lock()
		stream := make(chan []byte, 100)
		r.stream = stream
		r.changed.Broadcast()
		r.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_ = http.NewResponseController(w).Flush()
		for {
			select {
			case event := <-stream:
				fmt.Fprintf(w, "data: %s\n\n", event)
				_ = http.NewResponseController(w).Flush()
			case <-request.Context().Done():
				return
			}
		}
	}
	body, _ := io.ReadAll(request.Body)
	r.mu.Lock()
	defer r.mu.Unlock()
	var actual map[string]any
	_ = json.Unmarshal(body, &actual)
	if actual["location"] != nil {
		actual["location"] = map[string]any{"directory": "$cwd"}
	}
	if id, ok := actual["id"].(string); ok {
		r.message = id
		actual["id"] = "$message"
	}
	query := request.URL.Query()
	query.Del("location[directory]")
	path := request.URL.Path
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	for i, step := range r.steps {
		var expected map[string]any
		_ = json.Unmarshal(step.Body, &expected)
		if step.Method == request.Method && step.Path == path && reflect.DeepEqual(expected, actual) {
			r.used[i] = true
			r.changed.Broadcast()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(step.Status)
			_, _ = w.Write([]byte(strings.ReplaceAll(string(step.Answer), "$message", r.message)))
			return
		}
	}
	fmt.Fprintf(os.Stderr, "unexpected fixture request: %s %s %s\n", request.Method, path, body)
	os.Exit(clifixture.Mismatch)
}
