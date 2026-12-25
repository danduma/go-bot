package cliagents

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// reply is what a model says to one request.
type reply struct {
	wait   time.Duration // before the first word
	text   string
	pieces int           // that the text comes in
	pause  time.Duration // between them
	tool   string        // to call, instead of a text
	input  object
	status int // of a failure
	kind   string
	header map[string]string // also beside an answer
}

// question is what a request adds to the conversation since the model last spoke.
type question struct {
	texts   []string // of the user
	results int      // of tools
	helper  bool     // from a helper that Claude started
	body    string
}

// playedModel speaks Anthropic's protocol and answers as the test decides.
type playedModel struct {
	address string
	answer  func(question) reply

	mu    sync.Mutex
	asked []question
}

func playModel(t testing.TB, answer func(question) reply) *playedModel {
	t.Helper()
	// A port that nobody chose at random: tasks from channels can reach no other.
	listener, err := net.Listen("tcp", "127.0.0.1:18431")
	if err != nil {
		t.Fatal(err)
	}
	m := &playedModel{address: "http://" + listener.Addr().String(), answer: answer}
	server := &http.Server{Handler: m}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return m
}

// inTurn gives the answers one after the other, and then a text.
func inTurn(replies ...reply) func(question) reply {
	var mu sync.Mutex
	return func(q question) reply {
		mu.Lock()
		defer mu.Unlock()
		if len(replies) == 0 || q.helper {
			return reply{text: finalText}
		}
		next := replies[0]
		replies = replies[1:]
		return next
	}
}

func readQuestion(body []byte) question {
	var request struct {
		Tools    []struct{ Name string }
		Messages []struct {
			Role    string
			Content json.RawMessage
		}
	}
	_ = json.Unmarshal(body, &request)
	q := question{body: string(body)}
	// A helper cannot start helpers.
	q.helper = !slices.ContainsFunc(request.Tools, func(tool struct{ Name string }) bool { return tool.Name == "Agent" || tool.Name == "Task" })
	for _, message := range slices.Backward(request.Messages) {
		if message.Role == "assistant" {
			break
		}
		var text string
		if json.Unmarshal(message.Content, &text) == nil {
			q.texts = append([]string{text}, q.texts...)
			continue
		}
		var blocks []struct{ Type, Text string }
		_ = json.Unmarshal(message.Content, &blocks)
		var texts []string
		for _, block := range blocks {
			switch block.Type {
			case "text":
				texts = append(texts, block.Text)
			case "tool_result":
				q.results++
			}
		}
		q.texts = append(texts, q.texts...)
	}
	return q
}

func (m *playedModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if r.URL.Path != "/v1/messages" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"input_tokens":10}`)
		return
	}
	q := readQuestion(body)
	m.mu.Lock()
	m.asked = append(m.asked, q)
	number := len(m.asked)
	m.mu.Unlock()
	a := m.answer(q)
	for name, value := range a.header {
		w.Header().Set(name, value)
	}
	if a.status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		_ = json.NewEncoder(w).Encode(object{"type": "error", "error": object{"type": a.kind, "message": a.text}})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(name string, value object) {
		var out strings.Builder
		event(&out, name, value)
		_, _ = io.WriteString(w, out.String())
		w.(http.Flusher).Flush()
	}
	pause := func(d time.Duration) {
		select {
		case <-time.After(d):
		case <-r.Context().Done():
		}
	}
	pause(a.wait)
	send("message_start", object{"message": object{"id": fmt.Sprintf("msg_%04d", number), "type": "message", "role": "assistant", "model": "scripted",
		"content": []any{}, "usage": object{"input_tokens": 10, "cache_read_input_tokens": 90, "output_tokens": 1}}})
	reason := "end_turn"
	if a.tool != "" {
		reason = "tool_use"
		send("content_block_start", object{"index": 0, "content_block": object{"type": "tool_use", "id": fmt.Sprintf("toolu_%04d", number), "name": a.tool, "input": object{}}})
		send("content_block_delta", object{"index": 0, "delta": object{"type": "input_json_delta", "partial_json": encoded(a.input)}})
	} else {
		send("content_block_start", object{"index": 0, "content_block": object{"type": "text", "text": ""}})
		size := len(a.text)/max(1, a.pieces) + 1
		for piece := range slices.Chunk([]byte(a.text), size) {
			send("content_block_delta", object{"index": 0, "delta": object{"type": "text_delta", "text": string(piece)}})
			pause(a.pause)
		}
	}
	send("content_block_stop", object{"index": 0})
	send("message_delta", object{"delta": object{"stop_reason": reason}, "usage": object{"output_tokens": 5}})
	send("message_stop", object{})
}

func bash(command string) reply {
	return reply{tool: "Bash", input: object{"command": command, "description": "Work"}}
}

func inBackground(command string) reply {
	return reply{tool: "Bash", input: object{"command": command, "description": "Work", "run_in_background": true}}
}
