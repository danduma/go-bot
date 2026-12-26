package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"kami/internal/approvals"
	mcpconfig "kami/mcp"
)

func TestRegisteredScopeAndApprovedCallsKeepTheirOwner(t *testing.T) {
	p := newPages(t)
	m := openManager(t, ManagerOptions{})
	config := p.settings("").Servers["pages"]
	if err := m.Register(t.Context(), "pages", "connectors", config); err != nil {
		t.Fatal(err)
	}
	if !m.RegisteredBy("pages", "connectors") || m.RegisteredBy("pages", "plugin") || m.RegisteredBy("pages", "") {
		t.Fatal("incorrect registration ownership")
	}
	scope := m.NewRegisteredGuardedScope("connectors", func(string) bool { return true }, nil)
	defer scope.Close()
	read := findTool(t, scope, "read_mcp_resource")
	args := json.RawMessage(`{"server":"pages","uri":"memo://note"}`)
	if out, err := read.Execute(t.Context(), args); err != nil || !strings.Contains(out, "a note") {
		t.Fatal(out, err)
	}
	if out, err := m.CallRegisteredTool(t.Context(), "pages", "connectors", "create.page", json.RawMessage(`{"title":"approved"}`)); err != nil || out != "created" {
		t.Fatal(out, err)
	}
	if err := m.Release(t.Context(), "pages", "connectors"); err != nil {
		t.Fatal(err)
	}
	apply(t, m, p.settings(""))
	if m.RegisteredBy("pages", "connectors") {
		t.Fatal("configured server inherited registration")
	}
	if tools, err := scope.Tools(t.Context(), ""); err != nil || len(tools) != 0 {
		t.Fatalf("unrelated tools: %v %v", tools, err)
	}
	if sections, err := scope.Context(t.Context(), ""); err != nil || len(sections) != 0 {
		t.Fatalf("unrelated context: %v %v", sections, err)
	}
	if out, err := read.Execute(t.Context(), args); err == nil {
		t.Fatal("unrelated resource:", out)
	}
	if out, err := m.CallRegisteredTool(t.Context(), "pages", "connectors", "create.page", json.RawMessage(`{"title":"wrong"}`)); !errors.Is(err, approvals.ErrNotMade) {
		t.Fatal("unrelated held call:", out, err)
	}
	// The ordinary own-app/user-configured path still reaches this server.
	if out, err := m.CallTool(t.Context(), "pages", "create.page", json.RawMessage(`{"title":"own"}`)); err != nil || out != "created" {
		t.Fatal(out, err)
	}
	if p.changes.Load() != 2 {
		t.Fatal("unexpected changes:", p.changes.Load())
	}
}

func TestRegisteredResourceLookupChecksOwnerWhenSelectingConnection(t *testing.T) {
	p, other := newPages(t), newPages(t)
	m := openManager(t, ManagerOptions{})
	if err := m.Register(t.Context(), "pages", "connectors", p.settings("").Servers["pages"]); err != nil {
		t.Fatal(err)
	}
	// Replace the registration during the grant check, after the scope's first
	// ownership check but before resourceConnection selects the live connection.
	replace := false
	scope := m.NewRegisteredGuardedScope("connectors", func(string) bool {
		if replace {
			replace = false
			if err := m.Release(t.Context(), "pages", "connectors"); err != nil {
				t.Fatal(err)
			}
			apply(t, m, other.settings(""))
		}
		return true
	}, nil)
	defer scope.Close()
	read := findTool(t, scope, "read_mcp_resource")
	replace = true
	if out, err := read.Execute(context.Background(), json.RawMessage(`{"server":"pages","uri":"memo://note"}`)); err == nil {
		t.Fatal("replacement resource leaked:", out)
	}
}

func TestRegisteredCallWaitsForItsRegistrationAfterRestart(t *testing.T) {
	p := newPages(t)
	m := openManager(t, ManagerOptions{})
	type answer struct {
		text string
		err  error
	}
	result := make(chan answer, 1)
	go func() {
		text, err := m.CallRegisteredTool(t.Context(), "pages", "connectors", "look", json.RawMessage(`{}`))
		result <- answer{text, err}
	}()
	select {
	case got := <-result:
		t.Fatalf("did not wait for registration: %+v", got)
	case <-time.After(50 * time.Millisecond):
	}
	if err := m.Register(t.Context(), "pages", "connectors", mcpconfig.Server{Transport: "streamable-http", URL: p.url}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-result:
		if got.err != nil || got.text != "seen" {
			t.Fatal(got.text, got.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("call did not resume after registration")
	}
}
