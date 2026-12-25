package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/internal/approvals"
	"kami/internal/cliagents/tasks"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/kamitools"
)

// Agents call Kami over the socket. A helper has the access and the duties of the chat that
// its orchestrator works for, but talks to that orchestrator and never to the chat.
func TestAHelperWorksWithTheAccessOfItsOrchestrator(t *testing.T) {
	d := newDutyDesk(t, scriptedModel(t, func(int, string) []any { return backgroundText("Noted.") }))
	chat := uuid.NewString()
	if _, err := d.native.Activate(t.Context(), chat, false); err != nil {
		t.Fatal(err)
	}
	duty := d.set(t, "Tidy up", true)
	approval := taskApprovals{duties: d.duties, folder: d.folder, requests: d.desk.Get, tasks: new(atomic.Pointer[tasks.Service])}
	source := &cliToolSource{root: d.root, presets: newHostPresetRegistry(), connectors: d.accounts, approvals: approval}
	tape, _ := heldTurn(t, "start", "Done.")
	host := openRecordedTasks(t, d.native, d.root, tape, taskHooks{Deliver: deliverTaskNews(d.native, nil), Opened: approval.tasks.Store})
	folder, err := os.MkdirTemp("/tmp", "kami-cli12-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	socket := filepath.Join(folder, "kami.sock")
	catalog := &cliToolCatalog{engine: host.Engine, tasks: host.Tasks, source: source.tools}
	listener, err := listenCLITools(socket, catalog.resolve)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	client := func(id string) *kamitools.Client {
		t.Helper()
		ref := enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: id}
		var token string
		eventually(t, "the agent works", func() bool {
			session, err := host.Engine.ToolSessionFor(t.Context(), ref)
			token = session.Token
			return err == nil
		})
		return kamitools.NewClient(socket, token)
	}
	call := func(c *kamitools.Client, name string, arguments any) string {
		t.Helper()
		raw, _ := json.Marshal(arguments)
		result, err := c.Call(t.Context(), name, raw)
		if err != nil || result.IsError {
			t.Fatalf("%s: %+v, %v", name, result, err)
		}
		return result.Text
	}
	names := func(c *kamitools.Client) (all []string) {
		t.Helper()
		specs, err := c.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range specs {
			all = append(all, spec.Name)
		}
		return all
	}

	started, err := host.Tasks.Start(t.Context(), tasks.Start{Asker: chat, Workspace: t.TempDir(), Job: "Operations", Description: "Tidy the list", Prompt: "Tidy it.",
		Approval: tasks.Approval{Duties: []string{duty.Path}, AskFirst: true}})
	if err != nil {
		t.Fatal(err)
	}
	lead := client(started.Task.ID)
	var helper struct{ ID, Name string }
	if err := json.Unmarshal([]byte(call(lead, "start_helper", map[string]string{"name": "Cleaner", "job": "Operations", "prompt": "Delete item 1."})), &helper); err != nil || helper.Name != "Cleaner" {
		t.Fatal(helper, err)
	}
	cleaner := client(helper.ID)
	for _, name := range []string{"ask_kami", "start_helper", "read_agent", "stop_helper"} {
		if !slices.Contains(names(lead), name) || slices.Contains(names(cleaner), name) {
			t.Fatalf("%s is for orchestrators only: %q and %q", name, names(lead), names(cleaner))
		}
	}
	if out := call(cleaner, "connected_api", deleteItem(1)); out != approvals.WaitText {
		t.Fatal(out)
	}
	if r := d.waiting(t, 1); r.Chat != chat || r.Task != helper.ID || r.Duty != duty.Path || !r.AskFirst || len(d.web.made()) != 0 {
		t.Fatalf("%+v; changed: %v", r, d.web.made())
	}
	call(cleaner, "send_message", map[string]string{"to": started.Task.ID, "message": "Item 1 waits for the owner."})

	desk := taskDesk{host: func() *hostCLIAgents { return host }, chat: chat}
	read, err := desk.Read(t.Context(), started.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(read)
	for _, want := range []string{`"helpers":[{"agent_id":"` + helper.ID, `"fromName":"Cleaner"`, "Item 1 waits for the owner."} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("read_agent does not show %s: %s", want, data)
		}
	}
	if _, err := desk.Read(t.Context(), helper.ID); err == nil {
		t.Fatal("the chat can direct a helper")
	}
	if said := chatSaid(t, d.native, chat); strings.Contains(said, "Item 1 waits") {
		t.Fatalf("the chat heard the agents talk: %s", said)
	}
	if _, err := kamitools.NewClient(socket, helper.ID).List(context.Background()); err == nil {
		t.Fatal("an id opened the session of an agent")
	}
}

// A change that a helper asked for waits for the owner, also when the work around it is done.
// Only stopping or deleting the task takes it back.
func TestAFinishedHelpersRequestWaitsForTheOwner(t *testing.T) {
	for _, then := range []string{"approve", "stop", "delete"} {
		t.Run(then, func(t *testing.T) {
			d := newDutyDesk(t, scriptedModel(t, func(int, string) []any { return backgroundText("Noted.") }))
			chat := uuid.NewString()
			if _, err := d.native.Activate(t.Context(), chat, false); err != nil {
				t.Fatal(err)
			}
			duty := d.set(t, "Tidy up", true)
			approval := taskApprovals{duties: d.duties, folder: d.folder, requests: d.desk.Get, tasks: new(atomic.Pointer[tasks.Service])}
			source := &cliToolSource{root: d.root, presets: newHostPresetRegistry(), connectors: d.accounts, approvals: approval}
			// Both agents play this. The helper needs only the first turn, and the orchestrator
			// also one for the helper's result.
			tape, finish := heldTurn(t, "start", "My part.")
			first, err := os.ReadFile(tape)
			if err != nil {
				t.Fatal(err)
			}
			_, turn, _ := strings.Cut(string(first), `"thread":{"id":"fixture"}}}}`+"\n")
			second := strings.NewReplacer(`"id":3`, `"id":4`, "turn-start", "turn-two", "$m", "$n", "My part.", "Whole.").Replace(turn)
			if err := os.WriteFile(tape, []byte(string(first)+second), 0o600); err != nil {
				t.Fatal(err)
			}
			host := openRecordedTasks(t, d.native, d.root, tape, taskHooks{Deliver: deliverTaskNews(d.native, nil), Opened: approval.tasks.Store,
				Withdraw: func(task, why string) error { return d.desk.Withdraw(approvals.Origin{Task: task}, why) }})
			started, err := host.Tasks.Start(t.Context(), tasks.Start{Asker: chat, Workspace: t.TempDir(), Job: "Operations", Description: "Tidy the list", Prompt: "Tidy it.",
				Approval: tasks.Approval{Duties: []string{duty.Path}, AskFirst: true}})
			if err != nil {
				t.Fatal(err)
			}
			lead := started.Task.ID
			helper, err := host.Tasks.StartHelper(t.Context(), lead, tasks.HelperStart{Name: "Cleaner", Prompt: "Delete item 1."})
			if err != nil {
				t.Fatal(err)
			}
			var session cliagent.ToolSession
			eventually(t, "the helper works", func() bool {
				session, err = host.Engine.ToolSessionFor(t.Context(), enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: helper.Task.ID})
				return err == nil
			})
			tools, err := (&cliToolCatalog{engine: host.Engine, tasks: host.Tasks, source: source.tools}).resolve(t.Context(), session.Token)
			if err != nil {
				t.Fatal(err)
			}
			arguments, _ := json.Marshal(deleteItem(1))
			if out, err := cliSourceTestTool(t, tools.Tools, "connected_api").Execute(t.Context(), arguments); err != nil || out != approvals.WaitText {
				t.Fatal(out, err)
			}
			request := d.waiting(t, 1)
			finish()
			// The chat hears of the task after its helpers were closed.
			eventually(t, "the chat hears that the task is done", func() bool { return strings.Contains(chatSaid(t, d.native, chat), "Whole.") })
			if r := d.waiting(t, 1); r.ID != request.ID || r.Task != helper.Task.ID {
				t.Fatalf("%+v waits, not %+v", r, request)
			}
			switch then {
			case "approve":
				if _, err := d.desk.Answer(request.ID, request.Hash, true); err != nil {
					t.Fatal(err)
				}
				eventually(t, "the chat hears of the change", func() bool { return strings.Contains(chatSaid(t, d.native, chat), "Kami made it") })
				if made := d.web.made(); !slices.Equal(made, []string{"DELETE /api/v1/tasks/1"}) {
					t.Fatalf("changed: %v", made)
				}
				return
			case "stop":
				err = host.Tasks.Stop(t.Context(), chat, lead)
			case "delete":
				_, err = host.Tasks.Delete(t.Context(), chat, lead)
			}
			if err != nil {
				t.Fatal(err)
			}
			d.waiting(t, 0)
			if _, err := d.desk.Answer(request.ID, request.Hash, true); !errors.Is(err, approvals.ErrAnswered) || len(d.web.made()) != 0 {
				t.Fatalf("%v; changed: %v", err, d.web.made())
			}
		})
	}
}
