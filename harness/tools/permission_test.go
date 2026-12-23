package tools

import (
	"context"
	"encoding/json"
	"testing"

	"go-bot/harness/agent"
	"go-bot/harness/permission"
)

type scopeProbe struct{ mode permission.Mode }

func (*scopeProbe) Spec() agent.ToolSpec {
	return agent.ToolSpec{Name: "shellexecute", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}
}
func (*scopeProbe) Validate(json.RawMessage) error { return nil }
func (p *scopeProbe) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	p.mode = permission.From(ctx).Mode
	return "ran", nil
}

// Models often name a sandbox mode although the session already covers it.
func TestCoveredSandboxRequestRunsInTheSessionMode(t *testing.T) {
	for _, mode := range []permission.Mode{permission.WorkspaceWrite, permission.FullAccess} {
		probe := &scopeProbe{}
		tool := PermissionTool{Tool: probe, State: func() permission.State { return permission.State{Mode: mode, Approval: "never"} }}
		raw := json.RawMessage(`{"command":"true","sandbox_permissions":"workspace-write","justification":"Run it"}`)
		if out, err := tool.Execute(t.Context(), raw); err != nil || out != "ran" || probe.mode != mode {
			t.Fatalf("session mode %s: out=%q mode=%q err=%v", mode, out, probe.mode, err)
		}
	}
}

func TestWiderSandboxRequestNeedsAJustification(t *testing.T) {
	probe := &scopeProbe{}
	tool := PermissionTool{Tool: probe, State: func() permission.State {
		return permission.State{Mode: permission.WorkspaceWrite, Approval: "never"}
	}}
	raw := json.RawMessage(`{"command":"true","sandbox_permissions":"danger-full-access"}`)
	if _, err := tool.Execute(t.Context(), raw); err == nil || probe.mode != "" {
		t.Fatalf("ran with mode %q, err %v", probe.mode, err)
	}
}
