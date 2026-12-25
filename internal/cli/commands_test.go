package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"kami/harness/agent"
	"kami/harness/tools"
	"kami/internal/kamitools"
)

func TestShellListCallAndEmbeddedSkill(t *testing.T) {
	socketDir, err := os.MkdirTemp("", "kami-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	socket := filepath.Join(socketDir, "cli.sock")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "report.txt"), []byte("report"), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	// The shell uses only the tools bound to this session.
	server := &http.Server{Handler: kamitools.NewHandler(func(_ context.Context, value string) (kamitools.Session, error) {
		if value != "shell-session" {
			t.Errorf("identity=%q", value)
		}
		return kamitools.Session{Tools: []agent.Tool{tools.Present{Workspace: dir, CWD: func() string { return dir }}}}, nil
	})}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	t.Setenv("KAMI_SOCKET", socket)
	t.Setenv("KAMI_SESSION", "shell-session")
	var out, diagnostics bytes.Buffer
	if err := Run(t.Context(), []string{"tools", "list"}, nil, &out, &diagnostics); err != nil {
		t.Fatal(err)
	}
	var list []agent.ToolSpec
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list) != 1 || list[0].Name != "present" {
		t.Fatalf("list=%s err=%v", out.String(), err)
	}
	out.Reset()
	if err := Run(t.Context(), []string{"tools", "call", "present", "--json", `{"files":[{"path":"report.txt"}]}`}, nil, &out, &diagnostics); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "report.txt") {
		t.Fatalf("call=%s", out.String())
	}
	out.Reset()
	if err := Run(t.Context(), []string{"tools", "call", "connected_read", "--json", `{"id":"x"}`}, nil, &out, &diagnostics); err == nil {
		t.Fatal("unavailable tool succeeded")
	}
	out.Reset()
	if err := Run(t.Context(), []string{"skills", "get", "kami"}, nil, &out, &diagnostics); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "kami tools call") || !strings.Contains(out.String(), "ask_kami") {
		t.Fatal("incomplete skill")
	}
}

func TestCommandRejectsMalformedJSONBeforeSending(t *testing.T) {
	t.Setenv("KAMI_SESSION", "synthetic")
	var out bytes.Buffer
	err := Run(t.Context(), []string{"tools", "call", "present", "--json", `{bad`}, nil, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Fatalf("err=%v", err)
	}
}

func TestMCPExplicitSessionOverridesEnvironment(t *testing.T) {
	dir, err := os.MkdirTemp("", "kami-stdio-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "agents.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: kamitools.NewHandler(func(_ context.Context, value string) (kamitools.Session, error) {
		if value != "explicit-session" {
			t.Errorf("MCP identity=%q", value)
		}
		return kamitools.Session{}, nil
	})}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	t.Setenv("KAMI_SOCKET", socket)
	t.Setenv("KAMI_SESSION", "other-session")
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	done := make(chan error, 1)
	go func() {
		done <- Run(t.Context(), []string{"mcp", "--session", "explicit-session"}, left, left, io.Discard)
	}()
	client := sdk.NewClient(&sdk.Implementation{Name: "shell-mcp-test", Version: "1"}, nil)
	conn, err := client.Connect(t.Context(), &sdk.IOTransport{Reader: right, Writer: right}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	result, err := conn.ListTools(t.Context(), nil)
	if err != nil || len(result.Tools) != 0 {
		t.Fatalf("tools=%v err=%v", result, err)
	}
	_ = conn.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
