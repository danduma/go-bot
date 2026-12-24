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
)

// scriptedModel stands in for the model behind a CLI. It answers each request
// that offers tools with the next call, and every other request with a text.
type scriptedModel struct {
	address string

	mu       sync.Mutex
	calls    []toolCall
	made     int
	requests []string // the bodies, which hold the results of earlier calls
	problem  string
}

// toolCall is what the model asks the CLI to do, in the words of any of the CLIs.
type toolCall struct {
	names     []string // the first one that the CLI offers is used
	arguments map[string]any
}

const finalText = "The work is done."

func newScriptedModel(t *testing.T, calls ...toolCall) *scriptedModel {
	t.Helper()
	// A port that nobody chose at random: tasks from channels can reach no other.
	listener, err := net.Listen("tcp", "127.0.0.1:18431")
	if err != nil {
		t.Fatal(err)
	}
	m := &scriptedModel{address: "http://" + listener.Addr().String(), calls: calls}
	server := &http.Server{Handler: http.HandlerFunc(m.serve)}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return m
}

func (m *scriptedModel) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	path := r.URL.Path
	answer := map[string]func(*strings.Builder, *toolCall, string, int){
		"/v1/messages": anthropicAnswer, "/v1/responses": responsesAnswer, "/v1/chat/completions": completionsAnswer,
	}[path]
	if strings.Contains(path, ":streamGenerateContent") {
		answer = geminiAnswer
	}
	if answer == nil {
		m.note(r.Method + " " + path + " " + string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"models":[],"totalTokens":10,"input_tokens":10}`)
		return
	}
	call, name, number := m.next(string(body))
	var out strings.Builder
	answer(&out, call, name, number)
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, out.String())
}

func (m *scriptedModel) note(request string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, request)
}

func (m *scriptedModel) next(body string) (*toolCall, string, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, body)
	offered := offeredTools(body)
	if len(offered) == 0 || m.made >= len(m.calls) {
		return nil, "", len(m.requests)
	}
	call := m.calls[m.made]
	for _, name := range call.names {
		if slices.Contains(offered, name) {
			m.made++
			return &call, name, len(m.requests)
		}
	}
	if len(offered) > 3 {
		m.problem = fmt.Sprintf("the CLI offers none of %q, only %q", call.names, offered)
	}
	return nil, "", len(m.requests)
}

// offeredTools reads the names in the four ways the CLIs send them.
func offeredTools(body string) []string {
	var request struct {
		Tools []struct {
			Name                 string
			Function             struct{ Name string }
			FunctionDeclarations []struct{ Name string }
		}
	}
	_ = json.Unmarshal([]byte(body), &request)
	var names []string
	for _, tool := range request.Tools {
		names = append(names, tool.Name, tool.Function.Name)
		for _, declared := range tool.FunctionDeclarations {
			names = append(names, declared.Name)
		}
	}
	return slices.DeleteFunc(names, func(name string) bool { return name == "" })
}

type object = map[string]any

func event(out *strings.Builder, name string, value object) {
	data, _ := json.Marshal(value)
	if name != "" {
		value["type"] = name
		data, _ = json.Marshal(value)
		fmt.Fprintf(out, "event: %s\n", name)
	}
	fmt.Fprintf(out, "data: %s\n\n", data)
}

func encoded(arguments map[string]any) string {
	data, _ := json.Marshal(arguments)
	return string(data)
}

func anthropicAnswer(out *strings.Builder, call *toolCall, name string, number int) {
	event(out, "message_start", object{"message": object{"id": fmt.Sprint("msg_", number), "type": "message", "role": "assistant", "model": "scripted",
		"content": []any{}, "usage": object{"input_tokens": 10, "output_tokens": 1}}})
	reason := "end_turn"
	if call != nil {
		reason = "tool_use"
		event(out, "content_block_start", object{"index": 0, "content_block": object{"type": "tool_use", "id": fmt.Sprint("toolu_", number), "name": name, "input": object{}}})
		event(out, "content_block_delta", object{"index": 0, "delta": object{"type": "input_json_delta", "partial_json": encoded(call.arguments)}})
	} else {
		event(out, "content_block_start", object{"index": 0, "content_block": object{"type": "text", "text": ""}})
		event(out, "content_block_delta", object{"index": 0, "delta": object{"type": "text_delta", "text": finalText}})
	}
	event(out, "content_block_stop", object{"index": 0})
	event(out, "message_delta", object{"delta": object{"stop_reason": reason}, "usage": object{"output_tokens": 5}})
	event(out, "message_stop", object{})
}

func responsesAnswer(out *strings.Builder, call *toolCall, name string, number int) {
	id := fmt.Sprint("resp_", number)
	event(out, "response.created", object{"response": object{"id": id}})
	item := object{"type": "message", "role": "assistant", "id": fmt.Sprint("msg_", number), "content": []any{object{"type": "output_text", "text": finalText}}}
	if call != nil {
		item = object{"type": "function_call", "id": fmt.Sprint("fc_", number), "call_id": fmt.Sprint("call_", number), "name": name, "arguments": encoded(call.arguments)}
	}
	event(out, "response.output_item.done", object{"output_index": 0, "item": item})
	event(out, "response.completed", object{"response": object{"id": id, "usage": object{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15}}})
}

func completionsAnswer(out *strings.Builder, call *toolCall, name string, number int) {
	chunk := func(delta object, reason any) {
		event(out, "", object{"id": fmt.Sprint("chat_", number), "object": "chat.completion.chunk", "created": 1, "model": "scripted",
			"choices": []any{object{"index": 0, "delta": delta, "finish_reason": reason}}, "usage": object{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}})
	}
	if call != nil {
		chunk(object{"role": "assistant", "tool_calls": []any{object{"index": 0, "id": fmt.Sprint("call_", number), "type": "function",
			"function": object{"name": name, "arguments": encoded(call.arguments)}}}}, nil)
		chunk(object{}, "tool_calls")
	} else {
		chunk(object{"role": "assistant", "content": finalText}, nil)
		chunk(object{}, "stop")
	}
	out.WriteString("data: [DONE]\n\n")
}

func geminiAnswer(out *strings.Builder, call *toolCall, name string, _ int) {
	part := object{"text": finalText}
	if call != nil {
		part = object{"functionCall": object{"name": name, "args": call.arguments}}
	}
	event(out, "", object{"candidates": []any{object{"index": 0, "finishReason": "STOP", "content": object{"role": "model", "parts": []any{part}}}},
		"usageMetadata": object{"promptTokenCount": 10, "candidatesTokenCount": 5, "totalTokenCount": 15}})
}
