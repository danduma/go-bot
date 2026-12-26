package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"

	"kami/internal/approvals"
)

// toolKind names changes on servers that the owner added. Connections register
// their own kind, because each has its own access setting.
const toolKind = "mcp.tool"

const maxOutcome = 8000 // characters of an answer that go into the chat

type heldTool struct {
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args"`
}

// heldCall is how a Guard says that the call waits for the owner.
type heldCall struct{}

func (heldCall) Error() string      { return approvals.WaitText }
func (heldCall) ToolResult() string { return approvals.WaitText }

// Guard holds calls to servers that the owner added by hand, unless the server
// calls the tool read-only. next, if any, decides first and covers the servers of
// connections. Without a Chat in origin nothing is held.
func (m *Manager) Guard(origin approvals.Origin, next Guard) Guard {
	return func(ctx context.Context, server string, tool ToolDefinition, args json.RawMessage) error {
		if next != nil {
			if err := next(ctx, server, tool, args); err != nil {
				return err
			}
		}
		if tool.ReadOnly || m.options.Approvals == nil || origin.Chat == "" || !m.addedByOwner(server) {
			return nil
		}
		payload, err := json.Marshal(heldTool{tool.RawName, args})
		if err != nil {
			return err
		}
		var shown bytes.Buffer
		if err := json.Indent(&shown, args, "", "  "); err != nil {
			return err
		}
		from := origin
		from.Connection = server
		if _, err := m.options.Approvals.Create(approvals.Draft{Kind: toolKind, Origin: from, Card: approvals.Card{
			Title: "Make a change in " + server + "?", Detail: tool.RawName + "\n\n" + shown.String(), Payload: payload,
		}}); err != nil {
			return err
		}
		return heldCall{}
	}
}

func (m *Manager) addedByOwner(server string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry := m.entries[server]
	return entry != nil && entry.owner == ""
}

// callHeld runs a tool that the owner allowed.
func (m *Manager) callHeld(ctx context.Context, r approvals.Request) (string, error) {
	var held heldTool
	if err := json.Unmarshal(r.Payload, &held); err != nil {
		return "", notCalled(err)
	}
	text, err := m.CallTool(ctx, r.Connection, held.Tool, held.Args)
	if runes := []rune(text); len(runes) > maxOutcome {
		text = string(runes[:maxOutcome]) + "…"
	}
	return text, err
}

func notCalled(err error) error { return fmt.Errorf("%w: %w", approvals.ErrNotMade, err) }

// CallTool runs a tool, by the name its server gives it, for a change that the
// owner allowed. No Guard is asked. An error wraps approvals.ErrNotMade when the
// tool was not called; after any other error nobody knows what it changed.
//
// It waits up to RequestTimeout for a server that is not connected yet, because
// allowed changes also resume right after a restart.
func (m *Manager) CallTool(ctx context.Context, server, name string, args json.RawMessage) (string, error) {
	return m.callTool(ctx, server, "", name, args)
}

func (m *Manager) callTool(ctx context.Context, server, owner, name string, args json.RawMessage) (string, error) {
	tool, err := m.waitForTool(ctx, server, owner, name)
	if err != nil {
		return "", notCalled(err)
	}
	if err := tool.Validate(args); err != nil {
		return "", notCalled(err)
	}
	text, err := tool.Execute(ctx, args)
	var detail *Error
	var network *net.OpError
	if errors.As(err, &detail) && detail.Code == "MCP_TOOL_UNAVAILABLE" || // The tools were replaced just before the call.
		errors.As(err, &network) && network.Op == "dial" { // The server could not be reached.
		return "", notCalled(err)
	}
	return text, err
}

func (m *Manager) waitForTool(ctx context.Context, server, owner, name string) (*Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	for {
		changes, closed := m.Changes() // Before looking, so that no change is missed.
		tool, wait, err := m.findTool(server, owner, name)
		if !wait {
			return tool, err
		}
		select {
		case <-changes:
		case <-closed:
			return nil, err
		case <-ctx.Done():
			return nil, err
		}
	}
}

// findTool returns a tool that can be called now. wait says that the server may
// still connect by itself; err is then the reason to give when it does not.
func (m *Manager) findTool(server, owner, name string) (tool *Tool, wait bool, err error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry := m.entries[server]
	if entry == nil {
		return nil, true, fail("MCP_NOT_FOUND", "MCP server "+server+" is not there")
	}
	if owner != "" && (entry.owner != owner || !entry.registered) {
		return nil, false, fail("MCP_NOT_FOUND", "MCP server is not registered by "+owner+": "+server)
	}
	if entry.generation == nil || entry.generation.Err() != nil || entry.connection.ctx.Err() != nil {
		switch entry.status.State {
		case "connected", "connecting", "reconnecting": // Connected: it was lost just now.
			wait = true
		}
		return nil, wait, fail("MCP_SERVER_UNAVAILABLE", "MCP server "+server+" is not connected")
	}
	for _, tool := range entry.tools {
		if tool.definition.RawName == name {
			return tool, false, nil
		}
	}
	return nil, false, fail("MCP_UNKNOWN_TOOL", fmt.Sprintf("MCP server %s does not offer %q", server, name))
}
