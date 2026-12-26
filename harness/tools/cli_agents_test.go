package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type deskCalls struct {
	AgentDesk
	started AgentTask
	sent    [3]string
	change  AgentAccountChange
}

func (d *deskCalls) Start(_ context.Context, task AgentTask) (any, error) {
	d.started = task
	return map[string]string{"agent_id": "one"}, nil
}
func (d *deskCalls) Send(_ context.Context, id, message, question string) (any, error) {
	d.sent = [3]string{id, message, question}
	return nil, nil
}
func (d *deskCalls) ChangeAccount(_ context.Context, change AgentAccountChange) (any, error) {
	d.change = change
	return nil, nil
}

func TestAgentToolsPassTheirArguments(t *testing.T) {
	desk := &deskCalls{}
	call := func(name, arguments string) error {
		for _, tool := range AgentTools(desk, []string{"Researcher"}) {
			if !json.Valid(tool.Spec().Parameters) {
				t.Fatalf("%s has an invalid schema", tool.Spec().Name)
			}
			if tool.Spec().Name == name {
				_, err := tool.Execute(t.Context(), json.RawMessage(arguments))
				return err
			}
		}
		t.Fatal("no tool " + name)
		return nil
	}
	if err := call("subagent", `{"description":"Look","job":"Researcher","prompt":"Look it up.","agent":"claude","model":"opus","effort":"high","cwd":"site","also_write":["docs"],"worktree":true}`); err != nil {
		t.Fatal(err)
	}
	if got := desk.started; got.Agent != "claude" || got.Model != "opus" || got.Effort != "high" || got.CWD != "site" || len(got.AlsoWrite) != 1 || !got.Worktree {
		t.Fatalf("%+v", got)
	}
	if err := call("send_message", `{"agent_id":"one","message":"Blue.","question_id":"q"}`); err != nil || desk.sent != [3]string{"one", "Blue.", "q"} {
		t.Fatal(desk.sent, err)
	}
	if err := call("agent_account", `{"action":"note","account":"a","note":""}`); err != nil || desk.change.Note == nil || *desk.change.Note != "" {
		t.Fatalf("%+v %v", desk.change, err)
	}
	for label, fits := range map[string]bool{strings.Repeat("列", 41): true, strings.Repeat("ж", 61): true, strings.Repeat("列", 120): true, strings.Repeat("列", 121): false, strings.Repeat("a", 121): false} {
		for _, arguments := range []string{`{"description":"` + label + `","job":"Researcher","prompt":"Go."}`, `{"description":"Look","job":"` + label + `","prompt":"Go."}`} {
			if err := call("subagent", arguments); (err == nil) != fits {
				t.Errorf("%s: %v", arguments, err)
			}
		}
	}
	for name, wrong := range map[string]string{
		"subagent":        `{"description":"Look","job":"Researcher"}`,
		"send_message":    `{"agent_id":"one"}`,
		"interrupt_agent": `{}`,
		"read_agent":      `{"agent_id":""}`,
		"agent_account":   `{"action":"submit_code","sign_in":"x"}`,
		"agent_cli":       `{"action":"downgrade","agent":"codex"}`,
	} {
		if err := call(name, wrong); err == nil {
			t.Errorf("%s took %s", name, wrong)
		}
	}
	for _, tool := range AgentTools(desk, []string{"Researcher", "Editor"}) {
		if tool.Spec().Name == "subagent" && !strings.Contains(string(tool.Spec().Parameters), "Researcher, Editor") {
			t.Error("the designed jobs are not offered")
		}
	}
}
