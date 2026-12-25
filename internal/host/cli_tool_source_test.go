package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/clock"
	"kami/harness/memory"
	"kami/harness/schedule"
	sessionformat "kami/harness/session"
	"kami/harness/tools"
	"kami/internal/channels"
	"kami/internal/connectors"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/kamitools"
)

func TestCLIChannelCannotReadPrivateConnector(t *testing.T) {
	root := t.TempDir()
	channelPath := filepath.Join(root, "channels.db")
	channelService, err := channels.Open(t.Context(), channels.Options{Path: channelPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = channelService.Close() })
	connectorPath := filepath.Join(root, "connectors.db")
	connectorService, err := connectors.Open(t.Context(), connectors.Options{Path: connectorPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connectorService.Close() })
	// Seed the real stores with synthetic indexed documents; no connection is
	// started, so reading these tools cannot contact a provider.
	db, err := sql.Open("sqlite", connectorPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i, id := range []string{"shared", "private"} {
		raw, err := json.Marshal(connectors.Connection{ID: id, Service: "todoist", Method: "token", Name: id})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO connections(id,data) VALUES(?,?)", id, string(raw)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO docs(id,connection,source,item,version,title,author,url,at,body,seen)
			VALUES(?,?,'tasks','fixture','1',?,'fixture','',0,?,0)`, i+1, id, id, "synthetic "+id+" document"); err != nil {
			t.Fatal(err)
		}
	}
	ch := channels.Channel{ID: "member", ConnectionID: "fixture", Chat: "member", Grants: channels.Grants{Connectors: []string{"shared"}}, CreatedAt: clock.Now()}
	channelDB, err := sql.Open("sqlite", channelPath)
	if err != nil {
		t.Fatal(err)
	}
	defer channelDB.Close()
	raw, err := json.Marshal(ch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := channelDB.Exec("INSERT INTO channels(id,connection,chat,data) VALUES(?,?,?,?)", ch.ID, ch.ConnectionID, ch.Chat, string(raw)); err != nil {
		t.Fatal(err)
	}
	source := &cliToolSource{channels: channelService, connectors: connectorService}
	catalog := cliToolCatalog{source: source.tools}
	task := cliagent.ToolSession{Options: enginebridge.SessionOptions{Channel: ch.ID}}
	socketDir, err := os.MkdirTemp("", "kami-scope-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	socket := filepath.Join(socketDir, "kami.sock")
	listener, err := listenCLITools(socket, func(ctx context.Context, _ string) (kamitools.Session, error) {
		available, err := catalog.tools(ctx, task)
		return kamitools.Session{Tools: available}, err
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	client := kamitools.NewClient(socket, "synthetic-worker")
	result, err := client.Call(t.Context(), "connected_search", json.RawMessage(`{"query":"synthetic"}`))
	if err != nil || result.IsError || !strings.Contains(result.Text, "shared document") || strings.Contains(result.Text, "private document") {
		t.Fatalf("channel search: %+v %v", result, err)
	}
	result, err = client.Call(t.Context(), "connected_read", json.RawMessage(`{"id":1}`))
	if err != nil || result.IsError || !strings.Contains(result.Text, "shared document") {
		t.Fatalf("granted read: %+v %v", result, err)
	}
	result, err = client.Call(t.Context(), "connected_read", json.RawMessage(`{"id":2}`))
	if err != nil || !result.IsError || strings.Contains(result.Text, "private document") {
		t.Fatalf("private read: %+v %v", result, err)
	}
	// Confirm the private document exists and is readable by its owner.
	owner := cliSourceTestTool(t, connectorService.Tools(connectors.Scope{All: true}), "connected_read")
	text, err := owner.Execute(t.Context(), json.RawMessage(`{"id":2}`))
	if err != nil || !strings.Contains(text, "private document") {
		t.Fatalf("owner read: %s %v", text, err)
	}
}

func TestCLIWorkerScheduleReads(t *testing.T) {
	store := schedule.FileStore{Path: filepath.Join(t.TempDir(), "schedule.json")}
	record, err := schedule.NewAfter("fixture", "Fixture", "Synthetic reminder", 3600, clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(t.Context(), schedule.Document{Version: 1, Tasks: []schedule.Task{{
		SessionID: "parent", Record: record, Status: "inactive", DeliveryHistory: schedule.History{Records: []schedule.Receipt{}},
	}}}); err != nil {
		t.Fatal(err)
	}
	service, err := schedule.NewService(store, func(context.Context, string) (string, error) {
		t.Error("reading schedules must not deliver a reminder")
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	source := &cliToolSource{schedule: service}
	catalog := cliToolCatalog{source: source.tools}
	available, err := catalog.tools(t.Context(), cliagent.ToolSession{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"schedule_list", "schedule_view"} {
		tool := cliSourceTestTool(t, available, name)
		raw := json.RawMessage(`{}`)
		if name == "schedule_view" {
			raw = json.RawMessage(`{"id":"fixture"}`)
		}
		result, err := tool.Execute(t.Context(), raw)
		if err != nil || !strings.Contains(result, `"Synthetic reminder"`) || strings.Contains(result, "subagent_session") {
			t.Fatalf("%s: %s, %v", name, result, err)
		}
	}
	for _, tool := range available {
		if name := tool.Spec().Name; name == "schedule_create" || name == "schedule_edit" {
			t.Fatalf("worker advertised root-only tool %s", name)
		}
	}
}

// The plugin supplies a real memory tool, with the same contribution identity
// that active plugins attach to their tools.
type cliSourcePluginMemory struct{ tools.NativeMemory }

func (cliSourcePluginMemory) ContributionSource() string { return "plugin:fixture" }

func TestCLIChannelOwnerAndMemberTools(t *testing.T) {
	path := filepath.Join(t.TempDir(), "channels.db")
	service, err := channels.Open(t.Context(), channels.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	folder := memory.NewFolder(filepath.Join(t.TempDir(), "memory"))
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	path, _, err = folder.Save(t.Context(), memory.Note{Place: "me", Title: "Fixture", Body: "synthetic plugin note"}, memory.Source{By: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []bool{true, false} {
		name := "member"
		if owner {
			name = "owner"
		}
		t.Run(name, func(t *testing.T) {
			ch := channels.Channel{ID: name, ConnectionID: "fixture", Chat: name, Owner: owner, CreatedAt: clock.Now()}
			raw, err := json.Marshal(ch)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO channels(id, connection, chat, data) VALUES(?,?,?,?)", ch.ID, ch.ConnectionID, ch.Chat, string(raw)); err != nil {
				t.Fatal(err)
			}
			pluginCalls := 0
			source := &cliToolSource{channels: service, presets: newHostPresetRegistry(), plugins: func(context.Context, string) ([]agent.Tool, error) {
				pluginCalls++
				return []agent.Tool{cliSourcePluginMemory{tools.NativeMemory{Folder: folder}}}, nil
			}}
			task := cliagent.ToolSession{Session: enginebridge.SessionRef{Handle: "worker"}, Options: enginebridge.SessionOptions{Channel: ch.ID, Parent: "synthetic-parent", Workspace: t.TempDir(), ReadOnly: true}}
			scope, _, err := source.scope(t.Context(), task)
			if err != nil || scope.All != owner || !scope.ReadOnly || !scope.Unattended || scope.Origin.Chat != task.Options.Parent || scope.Origin.Task != task.Session.Handle {
				t.Fatalf("scope: %+v, %v", scope, err)
			}
			catalog := cliToolCatalog{source: source.tools}
			available, err := catalog.tools(t.Context(), task)
			if err != nil {
				t.Fatal(err)
			}
			if owner {
				if pluginCalls != 1 {
					t.Fatalf("owner plugin calls: %d", pluginCalls)
				}
				tool := cliSourceTestTool(t, available, "memory")
				args, _ := json.Marshal(map[string]string{"action": "read", "path": path})
				result, err := tool.Execute(t.Context(), args)
				if err != nil || !strings.Contains(result, "synthetic plugin note") {
					t.Fatalf("owner plugin: %s, %v", result, err)
				}
				tool = cliSourceTestTool(t, available, "channels")
				if _, err := tool.Execute(t.Context(), json.RawMessage(`{"action":"list"}`)); err != nil {
					t.Fatal(err)
				}
				if _, err := tool.Execute(t.Context(), json.RawMessage(`{"action":"configure","channel":"owner","instructions":"changed"}`)); err == nil {
					t.Fatal("worker configured channels")
				}
				if _, err := tool.Execute(t.Context(), json.RawMessage(`{"action":"post","channel":"owner","text":"synthetic"}`)); err == nil {
					t.Fatal("worker posted without an approval service")
				}
			} else {
				if pluginCalls != 0 {
					t.Fatal("member resolved owner plugins")
				}
				for _, tool := range available {
					if name := tool.Spec().Name; name == "memory" || name == "channels" || strings.HasPrefix(name, "schedule_") {
						t.Fatalf("member received owner tool: %s", name)
					}
				}
				tool := cliSourceTestTool(t, available, "channel")
				if _, err := tool.Execute(t.Context(), json.RawMessage(`{"action":"history"}`)); err != nil {
					t.Fatal(err)
				}
				if _, err := tool.Execute(t.Context(), json.RawMessage(`{"action":"set_instructions","instructions":"changed"}`)); err == nil {
					t.Fatal("member changed owner instructions")
				}
				// Granting memory restores that builtin, without enabling plugins.
				source.memory = folder
				ch.Grants.Memory = true
				raw, err := json.Marshal(ch)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec("UPDATE channels SET data=? WHERE id=?", string(raw), ch.ID); err != nil {
					t.Fatal(err)
				}
				available, err = catalog.tools(t.Context(), task)
				if err != nil {
					t.Fatal(err)
				}
				cliSourceTestTool(t, available, "memory")
				if pluginCalls != 0 {
					t.Fatal("memory grant enabled owner plugins")
				}
			}
		})
	}
}

func cliSourceTestTool(t *testing.T, available []agent.Tool, name string) agent.Tool {
	t.Helper()
	for _, tool := range available {
		if tool.Spec().Name == name {
			return tool
		}
	}
	t.Fatalf("missing tool %s", name)
	return nil
}

func TestCLIWorkerHonorsParentToolRestrictions(t *testing.T) {
	root := t.TempDir()
	registry := newHostPresetRegistry()
	definition := agentpreset.Definition{ID: "restricted", Tools: agentpreset.Selection{DenyNames: []string{"schedule_list", "memory"}}}
	if _, err := registry.Register(definition); err != nil {
		t.Fatal(err)
	}
	id := "00000000-0000-4000-8000-000000000009"
	store := sessionformat.FileStore{Root: sessionLogRoot(root), ProjectCWD: root,
		Claim: func(context.Context, string) (func(), error) { return func() {}, nil },
	}
	journal, err := store.Create(t.Context(), sessionformat.Header{Type: "session", Version: sessionformat.Version,
		ID: id, CreatedAt: clock.Now().UnixMilli(), CWD: root, AgentPreset: definition.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	service, err := schedule.NewService(schedule.FileStore{Path: filepath.Join(t.TempDir(), "schedule.json")}, func(context.Context, string) (string, error) {
		t.Error("listing tools must not deliver a reminder")
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	source := &cliToolSource{root: root, presets: registry, schedule: service, memory: memory.NewFolder(t.TempDir())}
	catalog := cliToolCatalog{source: source.tools}
	available, err := catalog.tools(t.Context(), cliagent.ToolSession{Options: enginebridge.SessionOptions{Parent: id}})
	if err != nil {
		t.Fatal(err)
	}
	cliSourceTestTool(t, available, "schedule_view")
	for _, tool := range available {
		if name := tool.Spec().Name; name == "schedule_list" || name == "memory" {
			t.Fatalf("parent's disabled tool was advertised: %s", name)
		}
	}
}
