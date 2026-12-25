package driver

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

const wholeMarker = `Zebra "Street" 9`

// wholeLines are a tool call whose arguments and answer have the marker after a long text,
// in the words of each CLI. The strings in them are JSON.
var wholeLines = map[string]func(events *Events, arguments, answer string){
	"codex": func(events *Events, arguments, answer string) {
		c := &codex{rpcProcess: wholeProcess(events), thread: "T"}
		for _, item := range []string{
			`{"id":"command","type":"commandExecution","command":` + arguments + `,"commandActions":[{"command":"cat notes"}],"aggregatedOutput":` + answer + `}`,
			`{"id":"edit","type":"fileChange","changes":[{"path":"notes.md","kind":{"type":"add"},"diff":` + arguments + `}]}`,
			`{"id":"mcp","type":"mcpToolCall","server":"kami","tool":"memory","arguments":{"text":` + arguments + `},"result":{"content":[{"type":"text","text":` + answer + `}]}}`,
			`{"id":"helper","type":"collabAgentToolCall","tool":"wait","agentsStates":{"one":{"status":"completed","message":` + answer + `}}}`,
		} {
			for _, method := range []string{"item/started", "item/completed"} {
				c.notified(method, json.RawMessage(`{"threadId":"T","turnId":"A","item":`+item+`}`))
			}
		}
		// Codex says what it searched for when it has done so.
		c.notified("item/started", json.RawMessage(`{"threadId":"T","turnId":"A","item":{"id":"search","type":"webSearch","query":""}}`))
		c.notified("item/completed", json.RawMessage(`{"threadId":"T","turnId":"A","item":{"id":"search","type":"webSearch","query":`+arguments+`}}`))
	},
	"agy": func(events *Events, arguments, answer string) {
		a := &acp{rpcProcess: wholeProcess(events), id: "S"}
		a.notified("session/update", json.RawMessage(`{"sessionId":"S","update":{"sessionUpdate":"tool_call","toolCallId":"1","kind":"edit","title":"notes.md","rawInput":{"Content":`+arguments+`}}}`))
		a.notified("session/update", json.RawMessage(`{"sessionId":"S","update":{"sessionUpdate":"tool_call_update","toolCallId":"1","status":"completed","rawOutput":{"exit_code":0,"output":`+answer+`}}}`))
	},
	"opencode": func(events *Events, arguments, answer string) {
		o := &openCode{rpcProcess: wholeProcess(events), seen: map[string]bool{}, names: map[string]string{}}
		o.called("1", "write", json.RawMessage(`{"path":"notes.md","content":`+arguments+`}`))
		var text string
		_ = json.Unmarshal([]byte(answer), &text)
		o.answered("1", []openCodeText{{text}}, openCodeExit{}, nil)
	},
	"claude": func(events *Events, arguments, answer string) {
		p := &claudeProcess{session: &claudeSession{events: events}, turn: &claudeTurn{id: "A", tools: map[string]string{}}}
		helper := "helper" // Its lines do not prove messages, of which there are none here.
		var line claudeLine
		line.Helper = &helper
		line.Message.Content = json.RawMessage(`[{"type":"tool_use","id":"1","name":"Write","input":{"file_path":"notes.md","content":` + arguments + `}}]`)
		p.said(line)
		line.Message.Content = json.RawMessage(`[{"type":"tool_result","tool_use_id":"1","content":[{"type":"text","text":` + answer + `}]}]`)
		p.repeated(line)
	},
}

func wholeProcess(events *Events) *rpcProcess {
	return &rpcProcess{session: &rpcSession{events: events}, turn: &rpcTurn{id: "A", tools: map[string]rpcTool{}}}
}

func TestToolEventsHaveWhatTheConversationKeeps(t *testing.T) {
	quoted, err := json.Marshal(strings.Repeat("ordinary text ", 60) + wholeMarker)
	if err != nil {
		t.Fatal(err)
	}
	for name, play := range wholeLines {
		t.Run(name, func(t *testing.T) {
			events, found := NewEvents(), map[Kind]int{}
			play(events, string(quoted), string(quoted))
			events.Close()
			for e := range events.Out() {
				if len(e.Text) > 500+len("…") {
					t.Errorf("%s shows %d bytes", e.Kind, len(e.Text))
				}
				if !strings.Contains(e.Whole, wholeMarker) {
					continue
				}
				found[e.Kind]++
				if !strings.HasPrefix(e.Whole, strings.TrimSuffix(e.Text, "…")) {
					t.Errorf("%q does not begin with %q", e.Whole, e.Text)
				}
			}
			calls, results := 1, 1
			if name == "codex" {
				calls, results = 4, 5
			}
			if found[ToolStarted] != calls || found[ToolEnded] != results {
				t.Errorf("the marker is in %v", found)
			}
		})
	}
}

func TestToolEventsHideSecretsAndKeepCharactersWhole(t *testing.T) {
	hidden := secrets{"token-1"}
	event := hidden.hideIn(hidden.ofTool(Event{}, strings.Repeat("é", 300)+"token-1", json.RawMessage(`{"key":"token-1","phone":15550100200}`)))
	if strings.Contains(event.Text+event.Whole, "token-1") || !strings.Contains(event.Whole, "15550100200") {
		t.Fatal(event)
	}
	if !utf8.ValidString(event.Text) || !strings.HasSuffix(event.Text, "é…") {
		t.Fatalf("%q", event.Text)
	}
	odd := secrets{}.ofTool(Event{}, "a"+strings.Repeat("é", 300))
	if !utf8.ValidString(odd.Text) || odd.Whole == "" {
		t.Fatalf("%q", odd.Text)
	}
	if short := (secrets{}).ofTool(Event{}, "pwd"); short.Text != "pwd" || short.Whole != "" {
		t.Fatal(short)
	}
}
