package llm

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRetryAfterReachesTheCaller(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(429)
		_, _ = io.WriteString(w, `{"error":{"message":"slow down"}}`)
	}))
	defer server.Close()
	client, err := NewClient(Endpoint{BaseURL: server.URL}, "m", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	for _, protocol := range []Protocol{Responses, ChatCompletions, AnthropicMessages} {
		for name, call := range map[string]func() (*Response, error){
			"generate": func() (*Response, error) { return client.GenerateWithProtocol(t.Context(), protocol, Request{}) },
			"stream":   func() (*Response, error) { return client.StreamWithProtocol(t.Context(), protocol, Request{}, nil) },
		} {
			_, err := call()
			if failure := NormalizeModelError("e", "m", err); failure == nil || failure.Code != ModelErrorUpstreamRateLimited || failure.RetryAfter != 7*time.Second {
				t.Errorf("%s %s: %+v", protocol, name, failure)
			}
		}
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{"": 0, "-3": 0, "soon": 0, "Thu, 01 Jan 2026 00:00:09 GMT": 9 * time.Second, "Wed, 31 Dec 2025 00:00:00 GMT": 0} {
		if got := retryAfter(value, now); got != want {
			t.Errorf("%q: %v", value, got)
		}
	}
}

func TestCutOffStreamsAreTemporary(t *testing.T) {
	for name, consume := range map[string]func(io.Reader, StreamSink, func()) (*Response, error){"responses": consumeResponsesStream, "chat": consumeChatStream, "anthropic": consumeAnthropicStream} {
		_, err := consume(strings.NewReader(""), func(StreamEvent) error { return nil }, nil)
		if failure := NormalizeModelError("e", "m", err); failure == nil || failure.Code != ModelErrorUpstreamStreamTruncated || !failure.Retryable() {
			t.Errorf("%s: %+v", name, failure)
		}
	}
}

func TestAnthropicCachesOnlyRepeatedPrefixesOfTheOfficialService(t *testing.T) {
	text := func(role, text string) Item {
		return Item{Type: "message", Role: role, Content: []ContentBlock{{Type: "text", Text: text}}}
	}
	request := Request{Tools: []Tool{{Name: "echo"}}, Input: []Item{text("system", "rules"), text("user", "one"), text("assistant", "two"), text("user", "three"), text("assistant", "four"), text("user", "five")}}
	body, err := encodeAnthropic("m", request, true, true)
	if err != nil {
		t.Fatal(err)
	}
	type block struct {
		Text  string          `json:"text"`
		Cache json.RawMessage `json:"cache_control"`
	}
	var wire struct {
		System   []block `json:"system"`
		Messages []struct {
			Content []block `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatal(err)
	}
	marked := []string{}
	for _, b := range wire.System {
		if b.Cache != nil {
			marked = append(marked, b.Text)
		}
	}
	for _, m := range wire.Messages {
		for _, b := range m.Content {
			if b.Cache != nil {
				marked = append(marked, b.Text)
			}
		}
	}
	if strings.Join(marked, " ") != "rules three five" {
		t.Fatalf("%v in %s", marked, body)
	}
	for _, c := range []struct {
		request  Request
		official bool
	}{{request, false}, {Request{Input: request.Input}, true}} {
		if body, err := encodeAnthropic("m", c.request, true, c.official); err != nil || strings.Contains(string(body), "cache_control") {
			t.Errorf("%s %v", body, err)
		}
	}
	if !officialAnthropic("https://api.anthropic.com/v1") || officialAnthropic("https://proxy.example.com/api.anthropic.com") {
		t.Error("wrong endpoint")
	}
}

func BenchmarkAnthropicLongAnswer(b *testing.B) {
	stream := anthropicFrame("message_start", `"message":{"id":"m","usage":{}}`) + anthropicFrame("content_block_start", `"index":0,"content_block":{"type":"text","text":""}`) +
		strings.Repeat(anthropicFrame("content_block_delta", `"index":0,"delta":{"type":"text_delta","text":"some words "}`), 5000) +
		anthropicFrame("content_block_stop", `"index":0`) + anthropicFrame("message_delta", `"delta":{"stop_reason":"end_turn"},"usage":{}`) + anthropicFrame("message_stop", "")
	for b.Loop() {
		if r, err := consumeAnthropicStream(strings.NewReader(stream), func(StreamEvent) error { return nil }, nil); err != nil || len(r.Output[0].Content[0].Text) != 55000 {
			b.Fatal(err)
		}
	}
}
