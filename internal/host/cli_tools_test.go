package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/memory"
	"kami/harness/tools"
	"kami/internal/channels"
	"kami/internal/cliagents"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/kamitools"
)

func TestCLIToolSocketRechecksScopeAndRestarts(t *testing.T) {
	socketDir, err := os.MkdirTemp("/tmp", "kami-cli9-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	socket := (cliagents.Folders{Root: socketDir}).ToolSocket()
	folder := memory.NewFolder(filepath.Join(t.TempDir(), "memory"))
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	var enabled atomic.Bool
	enabled.Store(true)
	session := "synthetic-session"
	files := t.TempDir()
	resolve := func(_ context.Context, token string) (kamitools.Session, error) {
		if token != session {
			return kamitools.Session{}, os.ErrPermission
		}
		var available []agent.Tool
		if enabled.Load() {
			available = []agent.Tool{tools.NativeMemory{Folder: folder}}
		}
		return kamitools.Session{Tools: available, FilesDir: files}, nil
	}
	server, err := listenCLITools(socket, resolve)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client := kamitools.NewClient(socket, session)
	listed, err := client.List(t.Context())
	if err != nil || len(listed) != 1 || listed[0].Name != "memory" {
		t.Fatalf("list: %+v %v", listed, err)
	}
	result, err := client.Call(t.Context(), "memory", json.RawMessage(`{"action":"save","place":"me","title":"Fixture","body":"synthetic note","type":"Note"}`))
	if err != nil || result.IsError {
		t.Fatalf("save: %+v %v", result, err)
	}
	path, _, err := folder.Save(t.Context(), memory.Note{Place: "me", Title: "Large fixture", Body: strings.Repeat("synthetic text ", 10000)}, memory.Source{By: "test"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"action": "read", "path": path})
	large, err := client.Call(t.Context(), "memory", raw)
	if err != nil || large.IsError || !strings.Contains(large.Text, "Full tool output saved to "+files) {
		t.Fatalf("large output: %+v %v", large, err)
	}
	saved, err := os.ReadDir(files)
	if err != nil || len(saved) != 1 {
		t.Fatalf("saved files: %+v %v", saved, err)
	}
	full, err := os.ReadFile(filepath.Join(files, saved[0].Name()))
	if err != nil || len(full) <= kamitools.LargeResultBytes {
		t.Fatalf("full output: %d bytes, %v", len(full), err)
	}
	enabled.Store(false)
	result, err = client.Call(t.Context(), "memory", json.RawMessage(`{"action":"search","query":"synthetic"}`))
	if err != nil || !result.IsError {
		t.Fatalf("disabled tool was called: %+v %v", result, err)
	}
	if _, err := kamitools.NewClient(socket, "other-session").List(t.Context()); err == nil {
		t.Fatal("unknown session listed tools")
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	server, err = listenCLITools(socket, resolve)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.List(t.Context()); err != nil {
		t.Fatalf("next request after restart: %v", err)
	}
}

func TestCLIQuestionRoleAndPresetSelection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		parent  string
		oneOff  bool
		channel bool
		want    bool
	}{
		{"orchestrator", "parent", false, false, true},
		{"workflow", "", true, false, false},
		{"helper", "", false, false, false},
		{"channel orchestrator", "parent", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			descriptor := cliagent.ToolSession{Options: enginebridge.SessionOptions{Parent: tc.parent, OneOff: tc.oneOff}}
			selection := agentpreset.Selection{}
			if tc.channel {
				selection = channelPresetDefinition(channels.Channel{}).Tools
			}
			source := func(context.Context, cliagent.ToolSession) ([]agent.Tool, agentpreset.Selection, error) {
				return []agent.Tool{tools.WebFetch{}, tools.NativeMemory{}}, selection, nil
			}
			catalog := cliToolCatalog{source: source}
			got, err := catalog.tools(t.Context(), descriptor)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, tool := range got {
				names = append(names, tool.Spec().Name)
			}
			if slices.Contains(names, "ask_kami") != tc.want {
				t.Fatalf("tools: %v", names)
			}
			if tc.channel && slices.Contains(names, "memory") {
				t.Fatalf("private memory leaked: %v", names)
			}
		})
	}
}

func TestAskKamiValidatesQuestion(t *testing.T) {
	tool := askKami{}
	for _, raw := range []string{`{}`, `{"question":" "}`, `{"question":4}`, `{"question":"x","parent":"forged"}`} {
		if tool.Validate(json.RawMessage(raw)) == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if err := tool.Validate(json.RawMessage(`{"question":"Which folder?"}`)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tool.Spec().Description, "orchestrator") {
		t.Fatal("missing role guidance")
	}
}
