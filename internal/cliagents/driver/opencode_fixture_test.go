package driver_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// OpenCode is a server, so its recordings are not lines that go in and out. Each line is a
// request with its answer, an event, or what became of the stream or the server:
//
//	{"method":"POST","path":"/api/session","body":{…},"status":200,"answer":{…}}
//	{"event":{"type":"session.execution.started",…}}
//	{"cut":true}    the stream breaks
//	{"killed":true} the server is killed
type openCodeStep struct {
	Method string          `json:"method,omitempty"`
	Path   string          `json:"path,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
	Status int             `json:"status,omitempty"`
	Answer json.RawMessage `json:"answer,omitempty"`
	Event  json.RawMessage `json:"event,omitempty"`
	Cut    bool            `json:"cut,omitempty"`
	Killed bool            `json:"killed,omitempty"`
	Number int             `json:"number,omitempty"` // joins an answer to its request in a raw recording
}

const (
	openCodeRole    = "KAMI_TEST_OPENCODE_ROLE" // replay, record or tools
	openCodeFile    = "KAMI_TEST_OPENCODE_FILE"
	openCodeProgram = "KAMI_TEST_OPENCODE_PROGRAM"
	openCodeFault   = "KAMI_TEST_OPENCODE_FAULT" // cut or killed, while recording
)

// TestOpenCodeProcess is what the driver starts in place of OpenCode.
func TestOpenCodeProcess(t *testing.T) {
	var err error
	switch os.Getenv(openCodeRole) {
	case "":
		return
	case "replay":
		err = replayOpenCode(os.Getenv(openCodeFile))
	case "record":
		err = recordOpenCode(os.Getenv(openCodeProgram), os.Getenv(openCodeFile), os.Getenv(openCodeFault))
	case "tools":
		err = serveTools()
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(86)
}

func serveAsOpenCode(handler http.Handler) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	fmt.Println("server listening on http://" + listener.Addr().String())
	return http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, password, _ := r.BasicAuth(); name != "opencode" || password != os.Getenv("OPENCODE_SERVER_PASSWORD") || password == "" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
}

// openCodeReplay answers requests as recorded. Events come after the changes that were
// asked for before them. The driver may read as often as it likes.
type openCodeReplay struct {
	mu      sync.Mutex
	changed *sync.Cond
	steps   []openCodeStep
	used    []bool
	stream  chan []byte
}

func replayOpenCode(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	r := &openCodeReplay{}
	r.changed = sync.NewCond(&r.mu)
	for line := range strings.Lines(string(data)) {
		var step openCodeStep
		if err := json.Unmarshal([]byte(line), &step); err != nil {
			return err
		}
		r.steps = append(r.steps, step)
	}
	r.used = make([]bool, len(r.steps))
	go r.play()
	return serveAsOpenCode(r)
}

func (r *openCodeReplay) play() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for at, step := range r.steps {
		switch {
		case step.Event != nil:
			for r.stream == nil {
				r.changed.Wait()
			}
			r.stream <- step.Event
		case step.Cut:
			close(r.stream)
			r.stream = nil
		case step.Killed:
			time.Sleep(50 * time.Millisecond) // for the last answer
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		case step.Method != http.MethodGet:
			for !r.used[at] {
				r.changed.Wait()
			}
		}
	}
}

func (r *openCodeReplay) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	if request.URL.Path == "/api/event" {
		stream := make(chan []byte, 1000)
		r.mu.Lock()
		r.stream = stream
		r.changed.Broadcast()
		r.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_ = http.NewResponseController(w).Flush()
		for event := range stream {
			fmt.Fprintf(w, "data: %s\n\n: heartbeat\n\n", event)
			_ = http.NewResponseController(w).Flush()
		}
		return
	}
	body, _ := io.ReadAll(request.Body)
	r.mu.Lock()
	found := -1
	for at, step := range r.steps {
		if step.Method == request.Method && step.Path == openCodePath(request.URL) && sameBody(step.Body, body) {
			found = at
			if !r.used[at] {
				break
			}
		}
	}
	if found < 0 {
		fmt.Fprintf(os.Stderr, "not in the recording: %s %s %s\n", request.Method, request.URL, body)
		os.Exit(86)
	}
	r.used[found] = true
	r.changed.Broadcast()
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(r.steps[found].Status)
	_, _ = w.Write(r.steps[found].Answer)
}

// openCodePath leaves out the folder, which is another one each time.
func openCodePath(address *url.URL) string {
	query := address.Query()
	query.Del("location[directory]")
	if len(query) == 0 {
		return address.Path
	}
	return address.Path + "?" + query.Encode()
}

func sameBody(want, got []byte) bool {
	var wanted, given any
	if json.Unmarshal(want, &wanted) != nil || json.Unmarshal(got, &given) != nil {
		return len(want) == 0 && len(got) == 0
	}
	if given, ok := given.(map[string]any); ok && given["location"] != nil {
		given["location"] = map[string]any{"directory": "$cwd"}
	}
	return reflect.DeepEqual(wanted, given)
}

// recordOpenCode runs the real program behind a proxy that writes down what both sides say.
func recordOpenCode(program, path, fault string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	var mu sync.Mutex
	count := 0
	write := func(step openCodeStep) {
		mu.Lock()
		defer mu.Unlock()
		data, _ := json.Marshal(step)
		_, _ = file.Write(append(data, '\n'))
	}
	// Its group is ours, so what ends us ends it too.
	command := exec.Command(program, os.Args[slices.Index(os.Args, "serve"):]...)
	command.Stderr = os.Stderr
	output, err := command.StdoutPipe()
	if err == nil {
		err = command.Start()
	}
	if err != nil {
		return err
	}
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil {
		return err
	}
	_, address, _ := strings.Cut(strings.TrimSpace(line), "http://")
	target := &url.URL{Scheme: "http", Host: address}
	prompts, broken := 0, false
	proxy := &httputil.ReverseProxy{FlushInterval: -1, Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(target) }}
	return serveAsOpenCode(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/event" {
			mu.Lock()
			refused := broken
			mu.Unlock()
			if refused {
				http.Error(w, "later", http.StatusServiceUnavailable)
				return
			}
			request, _ := http.NewRequest(http.MethodGet, target.String()+"/api/event", nil)
			request.Header = r.Header.Clone()
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return
			}
			defer response.Body.Close()
			lines, delivered, cut := bufio.NewReader(response.Body), 0, false
			for {
				line, err := lines.ReadBytes('\n')
				if err != nil {
					return
				}
				data, found := bytes.CutPrefix(line, []byte("data:"))
				kind := func(name string) bool { return bytes.Contains(data, []byte(`"type":"`+name+`"`)) }
				if fault == "cut" && kind("session.inbox.delivered") {
					if delivered++; delivered == 2 {
						mu.Lock()
						broken, cut = true, true
						mu.Unlock()
						write(openCodeStep{Cut: true})
						hijacked, _, _ := http.NewResponseController(w).Hijack()
						_ = hijacked.Close()
					}
				}
				if cut {
					if kind("session.execution.succeeded") {
						mu.Lock()
						broken = false
						mu.Unlock()
						return
					}
					continue
				}
				if found {
					write(openCodeStep{Event: bytes.TrimSpace(data)})
				}
				_, _ = w.Write(line)
				_ = http.NewResponseController(w).Flush()
			}
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		mu.Lock()
		count++
		number := count
		mu.Unlock()
		write(openCodeStep{Number: number, Method: r.Method, Path: openCodePath(r.URL), Body: body})
		answer := &openCodeAnswerWriter{ResponseWriter: w, status: http.StatusOK}
		r.Header.Del("Accept-Encoding")
		proxy.ServeHTTP(answer, r)
		write(openCodeStep{Number: number, Status: answer.status, Answer: answer.body.Bytes()})
		if fault == "killed" && strings.HasSuffix(r.URL.Path, "/prompt") {
			if prompts++; prompts == 2 {
				_ = http.NewResponseController(w).Flush()
				write(openCodeStep{Killed: true})
				_ = syscall.Kill(0, syscall.SIGKILL)
			}
		}
	}))
}

type openCodeAnswerWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (w *openCodeAnswerWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *openCodeAnswerWriter) Write(data []byte) (int, error) {
	w.body.Write(data)
	return w.ResponseWriter.Write(data)
}

func (w *openCodeAnswerWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// serveTools stands in for Kami's tools. The one tool says which session it belongs to.
func serveTools() error {
	lines := bufio.NewReader(os.Stdin)
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			return err
		}
		var request struct {
			ID     json.RawMessage
			Method string
			Params struct{ ProtocolVersion string }
		}
		if json.Unmarshal(line, &request) != nil || request.ID == nil {
			continue
		}
		answer := fields{"jsonrpc": "2.0", "id": request.ID}
		switch request.Method {
		case "initialize":
			answer["result"] = fields{"protocolVersion": request.Params.ProtocolVersion, "capabilities": fields{"tools": fields{}}, "serverInfo": fields{"name": "kami", "version": "1"}}
		case "tools/list":
			answer["result"] = fields{"tools": []any{fields{"name": "whoami", "description": "Says who asks", "inputSchema": fields{"type": "object", "properties": fields{}}}}}
		case "tools/call":
			answer["result"] = fields{"content": []any{fields{"type": "text", "text": "You are " + os.Getenv("KAMI_TOKEN")}}}
		default:
			answer["error"] = fields{"code": -32601, "message": "no"}
		}
		data, _ := json.Marshal(answer)
		fmt.Println(string(data))
	}
}

// openCodeModel plays the model on this computer, in the words of the older OpenAI API.
type openCodeModel struct {
	mu      sync.Mutex
	answers []openCodeReply
	asked   int
}

// openCodeReply is one answer of the model.
type openCodeReply struct {
	text, tool string
	arguments  fields
	delay      time.Duration
	status     int
	body       string
}

func serveModel(t *testing.T, model http.Handler) string {
	t.Helper()
	server := httptest.NewServer(model)
	t.Cleanup(server.Close)
	return server.URL
}

func (m *openCodeModel) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	answer := openCodeReply{text: "The work is done."}
	if len(m.answers) > 0 {
		answer, m.answers = m.answers[0], m.answers[1:]
	}
	m.asked++
	number := m.asked
	m.mu.Unlock()
	time.Sleep(answer.delay)
	if answer.status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.status)
		_, _ = io.WriteString(w, answer.body)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	chunk := func(delta fields, reason any) {
		data, _ := json.Marshal(fields{"id": "chat", "object": "chat.completion.chunk", "created": 1, "model": "played",
			"choices": []any{fields{"index": 0, "delta": delta, "finish_reason": reason}},
			"usage":   fields{"prompt_tokens": 100, "prompt_tokens_details": fields{"cached_tokens": 40}, "completion_tokens": 5, "total_tokens": 105}})
		fmt.Fprintf(w, "data: %s\n\n", data)
		_ = http.NewResponseController(w).Flush()
	}
	for word := range strings.SplitAfterSeq(answer.text, " ") {
		if word != "" {
			chunk(fields{"role": "assistant", "content": word}, nil)
		}
	}
	reason := "stop"
	if answer.tool != "" {
		arguments, _ := json.Marshal(answer.arguments)
		reason = "tool_calls"
		chunk(fields{"role": "assistant", "tool_calls": []any{fields{"index": 0, "id": fmt.Sprint("call_", number), "type": "function",
			"function": fields{"name": answer.tool, "arguments": string(arguments)}}}}, nil)
	}
	chunk(fields{}, reason)
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}
