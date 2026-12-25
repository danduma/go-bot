package workflow

import (
	"reflect"
	"strings"
	"testing"
)

func TestAnswerReadsOnlyWhatMatchesTheSchema(t *testing.T) {
	answer, err := NewAnswer(map[string]any{"type": "object", "required": []any{"count"}, "additionalProperties": false,
		"properties": map[string]any{"count": map[string]any{"type": "integer"}, "name": map[string]any{"type": "string"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{`{"count":2,"name":"a"}`, "\n {\"count\":2,\"name\":\"a\"}\n", "```json\n{\"count\":2,\"name\":\"a\"}\n```", "```\n{\"count\":2,\"name\":\"a\"}\n```"} {
		value, err := answer.Read(text)
		if err != nil || !reflect.DeepEqual(value, map[string]any{"count": 2.0, "name": "a"}) {
			t.Errorf("%q gives %#v, %v", text, value, err)
		}
	}
	for text, want := range map[string]string{
		"":                        "not one JSON value",
		"There are two.":          "not one JSON value",
		`{"count":2} {"count":3}`: "not one JSON value",
		`{"count":"two"}`:         "/count",
		`{"name":"a"}`:            "count",
		`{"count":2,"more":1}`:    "more",
		`[2]`:                     "object",
	} {
		value, err := answer.Read(text)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "kami.invalid") {
			t.Errorf("%q gives %#v, %v; want %q", text, value, err, want)
		}
	}
	if prompt := answer.Ask("Count."); !strings.HasPrefix(prompt, "Count.\n") || !strings.Contains(prompt, `"count":{"type":"integer"}`) {
		t.Fatalf("the prompt is %q", prompt)
	}
}
