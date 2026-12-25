package kamitools

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"kami/harness/agent"
	"kami/harness/tools"
	"kami/internal/mcpclient"
	mcpconfig "kami/mcp"
)

// Use the real file delivery tool, so the transport exercises Spec and Execute.
func sessionTools(t *testing.T) Session {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "report.txt"), []byte("report"), 0600); err != nil {
		t.Fatal(err)
	}
	return Session{Tools: []agent.Tool{tools.Present{Workspace: dir, CWD: func() string { return dir }}}, FilesDir: filepath.Join(dir, "files")}
}

func testSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "kami-mcp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "agents.sock")
}

func serveSocket(t *testing.T, path string, resolve Resolver) func() {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: NewHandler(resolve)}
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	return func() { _ = server.Close(); <-done }
}

func TestSocketScopeRestartAndExecute(t *testing.T) {
	session := sessionTools(t)
	var enabled atomic.Bool
	enabled.Store(true)
	resolve := func(_ context.Context, value string) (Session, error) {
		if value != "channel-session" {
			return Session{}, errors.New("invalid session")
		}
		if !enabled.Load() {
			return Session{FilesDir: session.FilesDir}, nil
		}
		return session, nil
	}
	socket := testSocket(t)
	stop := serveSocket(t, socket, resolve)
	t.Cleanup(func() { stop() })
	client := NewClient(socket, "channel-session")
	list, err := client.List(t.Context())
	if err != nil || len(list) != 1 || list[0].Name != "present" {
		t.Fatalf("list=%v err=%v", list, err)
	}
	result, err := client.Call(t.Context(), "present", json.RawMessage(`{"files":[{"path":"report.txt"}]}`))
	if err != nil || result.IsError || !strings.Contains(result.Text, "report.txt") {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	// Tools removed by scope must disappear and must not remain callable.
	enabled.Store(false)
	list, err = client.List(t.Context())
	if err != nil || len(list) != 0 {
		t.Fatalf("disabled list=%v err=%v", list, err)
	}
	result, err = client.Call(t.Context(), "present", json.RawMessage(`{}`))
	if err != nil || !result.IsError {
		t.Fatalf("disabled call=%+v err=%v", result, err)
	}
	if _, err := NewClient(socket, "owner-forgery").List(t.Context()); err == nil {
		t.Error("invalid session accepted")
	}
	stop()
	enabled.Store(true)
	stop = serveSocket(t, socket, resolve)

	list, err = client.List(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatalf("restart list=%v err=%v", list, err)
	}
	result, err = client.Call(t.Context(), "present", json.RawMessage(`{"files":[{"path":"report.txt"}]}`))
	if err != nil || result.IsError {
		t.Fatalf("restart call=%+v err=%v", result, err)
	}
}

func TestLargeResultStoredInSessionFiles(t *testing.T) {
	dir := t.TempDir()
	text := strings.Repeat("界", LargeResultBytes)
	preview, err := storeResult(dir, text)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("files=%v err=%v", entries, err)
	}
	path := filepath.Join(dir, entries[0].Name())
	data, err := os.ReadFile(path)
	if err != nil || string(data) != text {
		t.Fatalf("stored result differs: %v", err)
	}
	if !strings.Contains(preview, path) || len(preview) >= LargeResultBytes || !strings.Contains(preview, "界") {
		t.Fatalf("preview length=%d", len(preview))
	}
}

func TestRealMCPClientListsAndCallsThroughSocket(t *testing.T) {
	session := sessionTools(t)
	socket := testSocket(t)
	resolve := func(_ context.Context, value string) (Session, error) {
		if value != "worker" {
			return Session{}, errors.New("scope")
		}
		return session, nil
	}
	stop := serveSocket(t, socket, resolve)
	t.Cleanup(func() { stop() })
	left, right := net.Pipe()
	done := make(chan error, 1)
	defer left.Close()
	defer right.Close()
	go func() { done <- ServeMCP(t.Context(), NewClient(socket, "worker"), left, left) }()
	client := sdk.NewClient(&sdk.Implementation{Name: "transport-test", Version: "1"}, nil)
	conn, err := client.Connect(t.Context(), &sdk.IOTransport{Reader: right, Writer: right}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	list, err := conn.ListTools(t.Context(), nil)
	if err != nil || len(list.Tools) != 1 {
		t.Fatalf("list=%v err=%v", list, err)
	}
	result, err := conn.CallTool(t.Context(), &sdk.CallToolParams{Name: "present", Arguments: map[string]any{"files": []any{map[string]any{"path": "report.txt"}}}})
	if err != nil || result.IsError || len(result.Content) == 0 {
		t.Fatalf("call=%v err=%v", result, err)
	}
	stop()
	stop = serveSocket(t, socket, resolve)
	result, err = conn.CallTool(t.Context(), &sdk.CallToolParams{Name: "present", Arguments: map[string]any{"files": []any{map[string]any{"path": "report.txt"}}}})
	if err != nil || result.IsError {
		t.Fatalf("MCP call after socket restart=%v err=%v", result, err)
	}
	_ = conn.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPluginLargeOutputAndTenMinuteDeadline(t *testing.T) {
	text := strings.Repeat("plugin data\n", 12000)
	remote := sdk.NewServer(&sdk.Implementation{Name: "plugin", Version: "1"}, nil)
	remote.AddTool(&sdk.Tool{Name: "report", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}, nil
	})
	httpServer := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return remote }, nil))
	defer httpServer.Close()
	connection, err := mcpclient.Connect(t.Context(), "plugin", mcpconfig.Server{Transport: "streamable-http", URL: httpServer.URL}, mcpclient.ConnectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	discovery, err := connection.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(discovery.Tools) != 1 {
		t.Fatalf("tools=%v", discovery.Tools)
	}
	tool := mcpclient.NewTool(connection, discovery.Tools[0], mcpclient.ToolOptions{})
	dir := t.TempDir()
	socket := testSocket(t)
	stop := serveSocket(t, socket, func(ctx context.Context, value string) (Session, error) {
		if value != "plugin-session" {
			return Session{}, errors.New("scope")
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > ToolTimeout || time.Until(deadline) < 9*time.Minute {
			t.Error("missing ten-minute MCP deadline")
		}
		return Session{Tools: []agent.Tool{tool}, FilesDir: dir}, nil
	})
	defer stop()
	result, err := NewClient(socket, "plugin-session").Call(t.Context(), tool.Spec().Name, json.RawMessage(`{}`))
	if err != nil || result.IsError {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("files=%v err=%v", entries, err)
	}
	path := filepath.Join(dir, entries[0].Name())
	data, err := os.ReadFile(path)
	if err != nil || string(data) != text || !strings.Contains(result.Text, path) {
		t.Fatalf("large plugin output mismatch: %v", err)
	}
}
