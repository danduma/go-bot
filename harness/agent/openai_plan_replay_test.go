package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kami/thirdparty/llm"
)

func TestChatGPTPlanReplaySurvivesHistoryAndIsConnectionBound(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		input := body["input"].([]any)
		if calls == 1 {
			raw, _ := json.Marshal(input)
			if !strings.Contains(string(raw), `"encrypted_content":"opaque"`) || !strings.Contains(string(raw), `"namespace":"kami"`) {
				t.Error("harness dropped provider replay before the next tool step")
			}
		}
		if calls == 2 {
			raw, _ := json.Marshal(input)
			if strings.Contains(string(raw), "opaque") {
				t.Error("opaque replay crossed the selected model boundary")
			}
		}
		output := `[{"type":"reasoning","id":"reason","summary":[],"encrypted_content":"opaque"},{"type":"function_call","namespace":"kami","name":"verify","call_id":"call","arguments":"{}"}]`
		if calls > 0 {
			output = `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}]`
		}
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":%s}}\n\n", output)
	}))
	defer server.Close()
	client, _ := llm.NewClient(llm.Endpoint{BaseURL: server.URL, ChatGPTPlan: true}, "model", nil)
	adapter := LLMAdapter{EndpointURL: server.URL, Transport: client, Protocol: llm.Responses, PreserveResponsesReplay: true}
	ctx := WithModelRoute(context.Background(), ModelRoute{Provider: "connection", Model: "model"})
	first, e := adapter.Complete(ctx, []Message{{Role: "user", Content: "test"}}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if first.ProviderReplay == nil || len(first.ProviderReplay.Content) != 2 {
		t.Fatal("opaque native output was not captured")
	}
	message := Message{Role: "assistant", Content: first.Content, OrderedAssistantBlocks: first.OutputBlocks, ProviderReplay: first.ProviderReplay}
	// The same fields are durably stored and cold-replayed by NativeLoop.
	raw, _ := json.Marshal(message)
	var restored Message
	if json.Unmarshal(raw, &restored) != nil {
		t.Fatal("history decode")
	}
	history := []Message{{Role: "user", Content: "test"}, restored, {Role: "tool", ToolCallID: "call", Content: "OK"}}
	if _, e := adapter.Complete(ctx, history, nil); e != nil {
		t.Fatal(e)
	}
	changed := WithModelRoute(context.Background(), ModelRoute{Provider: "connection", Model: "another-model"})
	if _, e := adapter.Complete(changed, history, nil); e != nil {
		t.Fatal(e)
	}
	if calls != 3 {
		t.Fatal("missing replay request")
	}
}
