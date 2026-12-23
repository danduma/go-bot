package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChatGPTPlanCompleteConsumesStreamAndAdaptsRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid body")
		}
		if body["stream"] != true || body["store"] != false || body["max_output_tokens"] != nil {
			t.Error("plan request options")
		}
		input := body["input"].([]any)
		if input[0].(map[string]any)["role"] != "developer" || input[1].(map[string]any)["encrypted_content"] != "opaque" || input[2].(map[string]any)["namespace"] != "kami" {
			t.Error("plan replay lost system, reasoning, or namespace")
		}
		if body["tools"].([]any)[0].(map[string]any)["type"] != "namespace" {
			t.Error("tools were not namespaced")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"response\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"done\"}]}]}}\n\n")
	}))
	defer server.Close()
	client, e := NewClient(Endpoint{BaseURL: server.URL, ChatGPTPlan: true}, "fixture", nil)
	if e != nil {
		t.Fatal(e)
	}
	result, e := client.Generate(context.Background(), Request{MaxOutputTokens: 12, Input: []Item{{Type: "message", Role: "system", Content: []ContentBlock{{Type: "text", Text: "system"}}}, {Type: "reasoning", Raw: json.RawMessage(`{"type":"reasoning","encrypted_content":"opaque","summary":[]}`)}, {Type: "tool_call", Name: "read", CallID: "call", Arguments: "{}"}, {Type: "tool_result", CallID: "call", Content: []ContentBlock{{Type: "text", Text: "output"}}}, {Type: "unknown"}}, Tools: []Tool{{Name: "read", Parameters: json.RawMessage(`{"type":"object"}`)}}})
	if e != nil || result == nil || len(result.Output) != 1 || result.Output[0].Content[0].Text != "done" {
		t.Fatalf("Complete did not aggregate SSE: %v", e)
	}
}
func TestAPIKeyCompleteKeepsNonStreamingRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] != false || body["max_output_tokens"] != float64(12) {
			t.Error("ordinary connection changed")
		}
		_, _ = fmt.Fprint(w, `{"status":"completed","output":[]}`)
	}))
	defer server.Close()
	client, _ := NewClient(Endpoint{BaseURL: server.URL, APIKey: "fixture"}, "fixture", nil)
	if _, e := client.Generate(context.Background(), Request{MaxOutputTokens: 12}); e != nil {
		t.Fatal(e)
	}
}
