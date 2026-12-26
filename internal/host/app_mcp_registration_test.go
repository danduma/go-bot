package host

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/internal/approvals"
	"kami/internal/apps"
	"kami/internal/mcpclient"
	mcpconfig "kami/mcp"
)

func registrationTool(t *testing.T, c *connected, job apps.JobProcess, name string) agent.Tool {
	t.Helper()
	list, err := c.host.kamiTools(t.Context(), job)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list {
		if tool.Spec().Name == name {
			return tool
		}
	}
	t.Fatalf("missing tool %s", name)
	return nil
}

// Keep the SignIn connection, but let an unrelated server take its MCP name.
func replaceAppMCPRegistration(t *testing.T, c *connected, plugin bool) {
	t.Helper()
	if err := c.servers.Release(t.Context(), "notes", "connectors"); err != nil {
		t.Fatal(err)
	}
	config := mcpconfig.Server{Transport: "streamable-http", URL: c.toolServer("unrelated")}
	if plugin {
		if err := c.servers.Register(t.Context(), "notes", "plugin-instance", config); err != nil {
			t.Fatal(err)
		}
	} else {
		settings := mcpconfig.Settings{Servers: map[string]mcpconfig.Server{"notes": config}}
		if _, err := c.servers.Apply(t.Context(), settings); err != nil {
			t.Fatal(err)
		}
	}
	var conflict *mcpclient.Error
	if err := c.servers.Register(t.Context(), "notes", "connectors", config); !errors.As(err, &conflict) || conflict.Code != "MCP_NAME_CONFLICT" {
		t.Fatalf("wanted connector registration conflict, got %v", err)
	}
}

func TestMarketMCPRegistrationConflict(t *testing.T) {
	for _, plugin := range []bool{false, true} {
		name := "hand-added"
		if plugin {
			name = "plugin"
		}
		t.Run(name, func(t *testing.T) {
			c := newConnected(t)
			app := c.installJob("")
			job := apps.JobProcess{App: app.ID, Session: "registration-conflict", Temporary: t.TempDir()}
			defer c.host.closeScope(job.Session)
			c.grant(app, `{"connections":["notes"],"allowConnectionWrites":true}`)
			loader := registrationTool(t, c, job, "mcp__notes__load_tools")
			if _, err := loader.Execute(t.Context(), json.RawMessage(`{"tools":["look","create"]}`)); err != nil {
				t.Fatal(err)
			}
			look := registrationTool(t, c, job, "mcp__notes__look")
			create := registrationTool(t, c, job, "mcp__notes__create")
			resources := []agent.Tool{}
			for _, name := range []string{"list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource"} {
				resources = append(resources, registrationTool(t, c, job, name))
			}
			replaceAppMCPRegistration(t, c, plugin)
			list, err := c.host.kamiTools(t.Context(), job)
			if err != nil {
				t.Fatal(err)
			}
			for _, tool := range list {
				if strings.HasPrefix(tool.Spec().Name, "mcp__") || strings.Contains(tool.Spec().Name, "mcp_resource") {
					t.Errorf("unrelated MCP server exposed as %s", tool.Spec().Name)
				}
			}
			for _, tool := range append([]agent.Tool{look, create, loader}, resources...) {
				args := json.RawMessage(`{}`)
				if tool == loader {
					args = json.RawMessage(`{"tools":["look"]}`)
				} else if strings.Contains(tool.Spec().Name, "mcp_resource") {
					args = json.RawMessage(`{"server":"notes","uri":"memo://note"}`)
					if tool.Spec().Name != "read_mcp_resource" {
						args = json.RawMessage(`{"server":"notes"}`)
					}
				}
				if out, err := tool.Execute(t.Context(), args); err == nil {
					t.Errorf("stale %s succeeded: %s", tool.Spec().Name, out)
				}
			}
			waiting, err := c.desk.Waiting()
			if err != nil || len(waiting) != 0 || len(c.made()) != 0 {
				t.Fatalf("unexpected calls or approvals: %v %v %v", c.made(), waiting, err)
			}
		})
	}
}

func TestMarketMCPHeldCallKeepsRegistrationOwner(t *testing.T) {
	for _, plugin := range []bool{false, true} {
		name := "hand-added"
		if plugin {
			name = "plugin"
		}
		t.Run(name, func(t *testing.T) {
			c := newConnected(t)
			app := c.installJob("")
			job := apps.JobProcess{App: app.ID, Session: "held-registration", Temporary: t.TempDir()}
			c.grant(app, `{"connections":["notes"],"allowConnectionWrites":true}`)
			loader := registrationTool(t, c, job, "mcp__notes__load_tools")
			if _, err := loader.Execute(t.Context(), json.RawMessage(`{"tools":["create"]}`)); err != nil {
				t.Fatal(err)
			}
			create := registrationTool(t, c, job, "mcp__notes__create")
			if out, err := create.Execute(t.Context(), json.RawMessage(`{}`)); err != nil || out != approvals.WaitText {
				t.Fatal(out, err)
			}
			c.host.closeScope(job.Session)
			waiting, err := c.desk.Waiting()
			if err != nil || len(waiting) != 1 {
				t.Fatal(waiting, err)
			}
			replaceAppMCPRegistration(t, c, plugin)
			r := waiting[0]
			if _, err := c.desk.Answer(r.ID, r.Hash, true); err != nil {
				t.Fatal(err)
			}
			select {
			case outcome := <-c.reports:
				if outcome.State != approvals.Failed || len(c.made()) != 0 {
					t.Fatalf("held call reached replacement: %+v changes=%v", outcome, c.made())
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no held-call outcome")
			}
		})
	}
}
