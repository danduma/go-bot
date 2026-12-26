package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"kami/internal/approvals"
	mcpconfig "kami/mcp"
)

// pages is a tool server that counts the changes made on it.
type pages struct {
	url     string
	changes atomic.Int32
	last    atomic.Value // Arguments of the last change.
	drop    atomic.Bool  // Break the connection after a change instead of answering.
}

func newPages(t *testing.T) *pages {
	t.Helper()
	p := &pages{}
	server := sdk.NewServer(&sdk.Implementation{Name: "pages", Version: "1"}, nil)
	server.AddTool(&sdk.Tool{Name: "create.page", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"title": map[string]any{"type": "string"}}, "required": []string{"title"}}}, func(_ context.Context, r *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		p.changes.Add(1)
		p.last.Store(string(r.Params.Arguments))
		if strings.Contains(string(r.Params.Arguments), "broken") {
			return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: "stopped halfway"}}}, nil
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "created"}}}, nil
	})
	server.AddTool(&sdk.Tool{Name: "look", Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true}, InputSchema: map[string]any{"type": "object"}}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "seen"}}}, nil
	})
	server.AddResource(&sdk.Resource{Name: "note", URI: "memo://note"}, func(_ context.Context, r *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: r.Params.URI, MIMEType: "text/plain", Text: "a note"}}}, nil
	})
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			if p.drop.Load() && bytes.Contains(body, []byte(`"tools/call"`)) {
				p.changes.Add(1)
				panic(http.ErrAbortHandler)
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(web.Close)
	p.url = web.URL
	return p
}

func (p *pages) settings(loading string) mcpconfig.Settings {
	return mcpconfig.Settings{Servers: map[string]mcpconfig.Server{"pages": {Transport: "streamable-http", URL: p.url, ToolLoading: loading}}}
}

func openManager(t *testing.T, options ManagerOptions) *Manager {
	t.Helper()
	m := NewManager(t.Context(), options)
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	return m
}

func apply(t *testing.T, m *Manager, settings mcpconfig.Settings) {
	t.Helper()
	if _, err := m.Apply(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
}

func TestCallToolSaysWhetherTheToolWasCalled(t *testing.T) {
	p := newPages(t)
	m := openManager(t, ManagerOptions{})
	apply(t, m, p.settings("on-demand")) // No chat has loaded the tool.
	args := json.RawMessage(`{"title":"Trip"}`)
	if out, err := m.CallTool(t.Context(), "pages", "create.page", args); err != nil || out != "created" || p.last.Load() != `{"title":"Trip"}` {
		t.Fatalf("out=%q err=%v arguments=%v", out, err, p.last.Load())
	}
	for name, call := range map[string]struct{ tool, args string }{
		"unknown tool":      {"delete.page", `{}`},
		"public name":       {PublicToolName("pages", "create.page"), `{"title":"Trip"}`},
		"invalid arguments": {"create.page", `{"title":3}`},
	} {
		if _, err := m.CallTool(t.Context(), "pages", call.tool, json.RawMessage(call.args)); !errors.Is(err, approvals.ErrNotMade) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := p.changes.Load(); n != 1 {
		t.Fatalf("changes=%d", n)
	}
	// The tool ran, so whether something changed is not known.
	if _, err := m.CallTool(t.Context(), "pages", "create.page", json.RawMessage(`{"title":"broken"}`)); err == nil || errors.Is(err, approvals.ErrNotMade) || !strings.Contains(err.Error(), "stopped halfway") {
		t.Fatalf("tool error=%v", err)
	}
	p.drop.Store(true)
	if _, err := m.CallTool(t.Context(), "pages", "create.page", args); err == nil || errors.Is(err, approvals.ErrNotMade) {
		t.Fatalf("lost answer=%v", err)
	}
	if n := p.changes.Load(); n != 3 {
		t.Fatalf("a call was repeated or left out: changes=%d", n)
	}
	p.drop.Store(false)
	settings := p.settings("")
	off, server := false, settings.Servers["pages"]
	server.Enabled = &off
	settings.Servers["pages"] = server
	apply(t, m, settings)
	if _, err := m.CallTool(t.Context(), "pages", "create.page", args); !errors.Is(err, approvals.ErrNotMade) {
		t.Fatalf("switched off=%v", err)
	}
}

type unreachable struct{ calls atomic.Int32 }

func (u *unreachable) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		_ = r.Body.Close()
		if bytes.Contains(body, []byte(`"tools/call"`)) {
			u.calls.Add(1)
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
		}
		r = r.Clone(r.Context())
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestCallToolKnowsThatAnUnreachableServerChangedNothing(t *testing.T) {
	p, network := newPages(t), &unreachable{}
	m := openManager(t, ManagerOptions{Connection: ConnectionOptions{HTTPClient: &http.Client{Transport: network}}})
	apply(t, m, p.settings(""))
	if _, err := m.CallTool(t.Context(), "pages", "create.page", json.RawMessage(`{"title":"Trip"}`)); !errors.Is(err, approvals.ErrNotMade) || network.calls.Load() != 1 || p.changes.Load() != 0 {
		t.Fatalf("err=%v calls=%d changes=%d", err, network.calls.Load(), p.changes.Load())
	}
}

// After a restart, allowed changes are carried out while servers still connect.
func TestCallToolWaitsForAServerThatIsStillConnecting(t *testing.T) {
	p := newPages(t)
	m := openManager(t, ManagerOptions{})
	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := m.CallTool(short, "pages", "create.page", json.RawMessage(`{"title":"Trip"}`)); !errors.Is(err, approvals.ErrNotMade) {
		t.Fatalf("missing server=%v", err)
	}
	type answer struct {
		text string
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		text, err := m.CallTool(t.Context(), "pages", "create.page", json.RawMessage(`{"title":"Trip"}`))
		done <- answer{text, err}
	}()
	select {
	case got := <-done:
		t.Fatalf("did not wait: %+v", got)
	case <-time.After(50 * time.Millisecond):
	}
	apply(t, m, p.settings(""))
	select {
	case got := <-done:
		if got.err != nil || got.text != "created" || p.changes.Load() != 1 {
			t.Fatalf("answer=%+v changes=%d", got, p.changes.Load())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not go on when the server connected")
	}
}

type waits struct{}

func (waits) Error() string      { return "error text" }
func (waits) ToolResult() string { return "it waits" }

func TestAGuardCanAnswerInsteadOfTheTool(t *testing.T) {
	p := newPages(t)
	m := openManager(t, ManagerOptions{})
	apply(t, m, p.settings(""))
	scope := m.NewGuardedScope(func(context.Context, string, ToolDefinition, json.RawMessage) error { return waits{} })
	defer scope.Close()
	tool := findTool(t, scope, PublicToolName("pages", "create.page")).(*Tool)
	args := json.RawMessage(`{"title":"Trip"}`)
	result, err := tool.ExecuteResult(t.Context(), args)
	if err != nil || result.IsError || len(result.ContentBlocks) != 1 || result.ContentBlocks[0].Text != "it waits" || !strings.Contains(string(result.Meta), "it waits") {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if out, err := tool.Execute(t.Context(), args); err != nil || out != "it waits" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if p.changes.Load() != 0 {
		t.Fatal("the tool ran although the guard answered")
	}
}

func TestChangesOnServersTheOwnerAddedWaitForTheOwner(t *testing.T) {
	reports := make(chan approvals.Request, 4)
	held, err := approvals.Open(approvals.Options{Path: filepath.Join(t.TempDir(), "approvals.sqlite"), Report: func(_ context.Context, r approvals.Request) error {
		reports <- r
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := held.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	p := newPages(t)
	m := openManager(t, ManagerOptions{Approvals: held})
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	apply(t, m, p.settings(""))
	if err := m.Register(t.Context(), "plugin", "instance", p.settings("").Servers["pages"]); err != nil {
		t.Fatal(err)
	}
	origin := approvals.Origin{Chat: "chat", Task: "task"}
	call := func(guard Guard, server, tool, args string) (string, error) {
		t.Helper()
		scope := m.NewGuardedScope(guard)
		defer scope.Close()
		return findTool(t, scope, PublicToolName(server, tool)).(*Tool).Execute(t.Context(), json.RawMessage(args))
	}
	waiting := func(want int) []approvals.Request {
		t.Helper()
		list, err := held.Waiting()
		if err != nil || len(list) != want {
			t.Fatalf("waiting=%+v err=%v", list, err)
		}
		return list
	}
	guard := m.Guard(origin, nil)

	if out, err := call(guard, "pages", "look", `{}`); err != nil || out != "seen" {
		t.Fatalf("reading: %q %v", out, err)
	}
	refuse := m.Guard(origin, func(context.Context, string, ToolDefinition, json.RawMessage) error { return errors.New("not here") })
	if _, err := call(refuse, "pages", "create.page", `{"title":"Trip"}`); err == nil || err.Error() != "not here" {
		t.Fatalf("the other guard did not count: %v", err)
	}
	waiting(0)
	// Servers of plugins and connections have their own rules, and a session
	// without a chat has nobody to ask.
	if out, err := call(guard, "plugin", "create.page", `{"title":"Trip"}`); err != nil || out != "created" {
		t.Fatalf("plugin: %q %v", out, err)
	}
	if out, err := call(m.Guard(approvals.Origin{}, nil), "pages", "create.page", `{"title":"Trip"}`); err != nil || out != "created" {
		t.Fatalf("no chat: %q %v", out, err)
	}
	waiting(0)
	if n := p.changes.Load(); n != 2 {
		t.Fatalf("changes=%d", n)
	}

	for _, allow := range []bool{true, false} {
		before := p.changes.Load()
		if out, err := call(guard, "pages", "create.page", `{"title":"Held"}`); err != nil || out != approvals.WaitText {
			t.Fatalf("held: %q %v", out, err)
		}
		r := waiting(1)[0]
		if r.Chat != "chat" || r.Task != "task" || r.Connection != "pages" || !strings.Contains(r.Title, "pages") || !strings.Contains(r.Detail, "create.page") || !strings.Contains(r.Detail, "Held") {
			t.Fatalf("card=%+v", r)
		}
		if p.changes.Load() != before {
			t.Fatal("the change was made before the owner allowed it")
		}
		if _, err := held.Answer(r.ID, r.Hash, allow); err != nil {
			t.Fatal(err)
		}
		select {
		case r = <-reports:
		case <-time.After(10 * time.Second):
			t.Fatal("no outcome")
		}
		made := p.changes.Load() - before
		if allow && (r.State != approvals.Done || r.Outcome != "created" || made != 1 || p.last.Load() != `{"title":"Held"}`) {
			t.Fatalf("allowed: %+v changes=%d arguments=%v", r, made, p.last.Load())
		}
		if !allow && (r.State != approvals.Refused || made != 0) {
			t.Fatalf("refused: %+v changes=%d", r, made)
		}
	}
}

func TestAFilteredScopeHasOnlyTheServersItMayUse(t *testing.T) {
	mine, other := newPages(t), newPages(t)
	m := openManager(t, ManagerOptions{})
	apply(t, m, mcpconfig.Settings{Servers: map[string]mcpconfig.Server{
		"mine":  mine.settings("on-demand").Servers["pages"],
		"eager": mine.settings("").Servers["pages"],
		"other": other.settings("").Servers["pages"],
	}})
	var granted sync.Map
	granted.Store("mine", true)
	granted.Store("eager", true)
	asked := []string{}
	scope := m.NewFilteredGuardedScope(func(server string) bool { _, ok := granted.Load(server); return ok },
		func(_ context.Context, server string, _ ToolDefinition, _ json.RawMessage) error {
			asked = append(asked, server)
			return nil
		})
	defer scope.Close()
	names := func() []string {
		t.Helper()
		list, err := scope.Tools(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, tool := range list {
			out = append(out, tool.Spec().Name)
		}
		slices.Sort(out)
		return out
	}
	resources := []string{"list_mcp_resource_templates", "list_mcp_resources", "read_mcp_resource"}
	want := append([]string{PublicToolName("eager", "create.page"), PublicToolName("eager", "look"), PublicToolName("mine", "load_tools")}, resources...)
	slices.Sort(want)
	if got := names(); !slices.Equal(got, want) {
		t.Fatalf("tools=%v, want %v", got, want)
	}
	sections, err := scope.Context(t.Context(), "")
	if err != nil || len(sections) == 0 {
		t.Fatal(sections, err)
	}
	for _, section := range sections {
		if strings.Contains(section.Name+section.Text, "other") {
			t.Errorf("the context names another server: %+v", section)
		}
	}

	loader := findTool(t, scope, PublicToolName("mine", "load_tools"))
	if _, err := loader.Execute(t.Context(), json.RawMessage(`{"tools":["look"]}`)); err != nil {
		t.Fatal(err)
	}
	look := findTool(t, scope, PublicToolName("mine", "look"))
	if out, err := look.Execute(t.Context(), json.RawMessage(`{}`)); err != nil || out != "seen" || !slices.Equal(asked, []string{"mine"}) {
		t.Fatalf("out=%q err=%v asked=%v", out, err, asked)
	}
	list, templates, read := findTool(t, scope, "list_mcp_resources"), findTool(t, scope, "list_mcp_resource_templates"), findTool(t, scope, "read_mcp_resource")
	if out, err := read.Execute(t.Context(), json.RawMessage(`{"server":"mine","uri":"memo://note"}`)); err != nil || !strings.Contains(out, "a note") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	refused := func(what string, call func() (string, error)) {
		t.Helper()
		out, err := call()
		var detail *Error
		if !errors.As(err, &detail) || detail.Code != "MCP_NOT_FOUND" {
			t.Errorf("%s: out=%q err=%v", what, out, err)
		}
	}
	resourcesRefused := func(server string) {
		t.Helper()
		refused("list "+server, func() (string, error) {
			return list.Execute(t.Context(), json.RawMessage(`{"server":"`+server+`"}`))
		})
		refused("templates "+server, func() (string, error) {
			return templates.Execute(t.Context(), json.RawMessage(`{"server":"`+server+`"}`))
		})
		refused("read "+server, func() (string, error) {
			return read.Execute(t.Context(), json.RawMessage(`{"server":"`+server+`","uri":"memo://note"}`))
		})
	}
	resourcesRefused("other")

	// Tools that the session still has stop with the grant.
	create := findTool(t, scope, PublicToolName("eager", "create.page"))
	granted.Delete("mine")
	refused("loaded tool", func() (string, error) { return look.Execute(t.Context(), json.RawMessage(`{}`)) })
	refused("loader", func() (string, error) { return loader.Execute(t.Context(), json.RawMessage(`{"tools":["look"]}`)) })
	resourcesRefused("mine")
	granted.Delete("eager")
	refused("change", func() (string, error) {
		return create.Execute(t.Context(), json.RawMessage(`{"title":"Trip"}`))
	})
	if len(asked) != 1 || mine.changes.Load() != 0 {
		t.Errorf("asked=%v changes=%d", asked, mine.changes.Load())
	}
	if got := names(); len(got) != 0 {
		t.Errorf("tools without any server: %v", got)
	}
}
