package host

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/internal/approvals"
	"kami/internal/connectors"
)

// A connection cannot register its tool server while one that the owner added by
// hand has its name. Changes on the owner's server must still wait, and then run.
func TestHandAddedServerWithTheNameOfAConnection(t *testing.T) {
	c := newConnected(t)
	name, ask := "home", connectors.Ask
	added, err := c.host.connectors.Add(t.Context(), connectors.Input{Service: "custom", Name: &name, URL: c.toolServer("unrelated"), Values: map[string]string{"token": "synthetic"}, Access: &ask})
	if err != nil || added.ID != name || added.Method != connectors.SignIn {
		t.Fatalf("%+v %v", added, err)
	}
	create := func(scope connectors.Scope) agent.Tool {
		t.Helper()
		tools := c.servers.NewGuardedScope(c.servers.Guard(scope.Origin, c.host.connectors.Guard(scope)))
		t.Cleanup(tools.Close)
		find := func(name string) agent.Tool {
			t.Helper()
			list, err := tools.Tools(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			for _, tool := range list {
				if tool.Spec().Name == name {
					return tool
				}
			}
			return nil
		}
		if loader := find("mcp__home__load_tools"); loader != nil {
			if _, err := loader.Execute(t.Context(), json.RawMessage(`{"tools":["create"]}`)); err != nil {
				t.Fatal(err)
			}
		}
		tool := find("mcp__home__create")
		if tool == nil {
			t.Fatal("the server does not offer its tool")
		}
		return tool
	}
	chat := connectors.Scope{All: true, Origin: approvals.Origin{Chat: "main"}}

	shared := chat
	shared.ReadOnly = true
	if out, err := create(shared).Execute(t.Context(), json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "only look things up") {
		t.Fatalf("a change where only reading is allowed: %q %v", out, err)
	}
	// Without a chat nothing can wait there, and nobody is here to answer.
	if out, err := create(connectors.Scope{All: true, Unattended: true}).Execute(t.Context(), json.RawMessage(`{}`)); err == nil {
		t.Fatalf("a change that nobody allowed: %q", out)
	}
	if waiting, err := c.desk.Waiting(); err != nil || len(waiting) != 0 || len(c.made()) != 0 {
		t.Fatal(waiting, err, c.made())
	}

	if out, err := create(chat).Execute(t.Context(), json.RawMessage(`{}`)); err != nil || out != approvals.WaitText {
		t.Fatalf("%q %v", out, err)
	}
	waiting, err := c.desk.Waiting()
	if err != nil || len(waiting) != 1 || len(c.made()) != 0 {
		t.Fatal(waiting, err, c.made())
	}
	if r := waiting[0]; r.Kind != "mcp.tool" || r.Chat != "main" || r.Connection != name {
		t.Errorf("%+v", r)
	}
	if _, err := c.desk.Answer(waiting[0].ID, waiting[0].Hash, true); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-c.reports:
		if r.State != approvals.Done {
			t.Fatalf("the allowed change was not made: %s %s", r.State, r.Outcome)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no report")
	}
	if made := c.made(); len(made) != 1 || !strings.Contains(made[0], name) {
		t.Fatal(made)
	}
}
