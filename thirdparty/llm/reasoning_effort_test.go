package llm

import (
	"encoding/json"
	"testing"
)

func TestReasoningEffortPrecedence(t *testing.T) {
	for _, test := range []struct{ env, request, want string }{
		{"", "", "medium"}, {"low", "", "low"}, {"low", "high", "high"},
	} {
		t.Setenv("GO_BOT_REASONING_EFFORT", test.env)
		client := &Client{model: "model"}
		_, body, err := client.requestBody(Responses, Request{ReasoningEffort: test.request}, false)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct{ Reasoning struct{ Effort string } }
		if err := json.Unmarshal(body, &wire); err != nil || wire.Reasoning.Effort != test.want {
			t.Fatalf("env %q request %q: got %q, want %q (%v)", test.env, test.request, wire.Reasoning.Effort, test.want, err)
		}
	}
}
