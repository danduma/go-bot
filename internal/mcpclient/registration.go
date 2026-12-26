package mcpclient

import (
	"context"
	"encoding/json"
)

// RegisteredBy distinguishes a service's registration from a configured or
// plugin server that happens to have the same name. Connection state does not
// affect ownership: a registered server can reconnect or wait for sign-in.
func (m *Manager) RegisteredBy(name, owner string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry := m.entries[name]
	return owner != "" && entry != nil && entry.registered && entry.owner == owner
}

// NewRegisteredGuardedScope restricts a filtered scope to registrations made by
// owner. It also binds resource lookups to that owner when they select a connection.
func (m *Manager) NewRegisteredGuardedScope(owner string, allowServer func(string) bool, guard Guard) *Scope {
	s := m.NewFilteredGuardedScope(allowServer, guard)
	s.owner = owner
	return s
}

// CallRegisteredTool resumes an approved service call without letting a different
// registrant inherit that approval when it takes the server's name.
func (m *Manager) CallRegisteredTool(ctx context.Context, server, owner, name string, args json.RawMessage) (string, error) {
	if owner == "" {
		return "", notCalled(fail("MCP_NOT_FOUND", "MCP registration owner is required"))
	}
	return m.callTool(ctx, server, owner, name, args)
}
