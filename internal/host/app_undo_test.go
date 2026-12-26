package host

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/harness/tools"
	"kami/internal/approvals"
	"kami/internal/apps"
	"kami/internal/cliagents/tasks"
)

func (f *appChatFixture) publish(app apps.App, source string) apps.App {
	f.Helper()
	dist := filepath.Join(app.ProjectPath, "dist")
	if err := errors.Join(os.MkdirAll(dist, 0o700), os.WriteFile(filepath.Join(app.ProjectPath, "main.js"), []byte(source), 0o600),
		os.WriteFile(filepath.Join(dist, "index.html"), []byte("<h1>"+source+"</h1>"), 0o600)); err != nil {
		f.Fatal(err)
	}
	published, err := f.store.PublishFiles(f.Context(), app.ID, app.ProjectPath, "dist")
	if err != nil {
		f.Fatal(err)
	}
	return published
}

// saved is all that is written below a folder.
func saved(t *testing.T, folder string) string {
	t.Helper()
	var out strings.Builder
	if err := filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		out.Write(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// The agent is at work when the owner undoes the last change, and hears of it then. Its next
// work, and that of an agent after a restart, begins with the same advice.
func TestTheAppsAgentReadsItsFilesAgainAfterAnUndo(t *testing.T) {
	f := newAppChatFixture(t)
	app := f.app("Budget", "")
	first := f.publish(app, "totals")
	second := f.publish(app, "totals and dark mode")
	tape, finish := appTape(t)
	noTopic := func(context.Context, tasks.Task) (string, error) { return "", nil }
	host := openRecordedTasks(t, f.native, f.root, tape, taskHooks{Deliver: f.chats.news(deliverTaskNews(f.native, nil), nil), Context: f.chats.notes(noTopic)})
	f.chats.agents = func() *hostCLIAgents { return host }
	ask := func(prompt string) string {
		t.Helper()
		desk := taskDesk{host: f.chats.agents, chat: app.Chat, workspace: app.ProjectPath, apps: f.chats}
		if _, err := desk.Start(t.Context(), tools.AgentTask{Description: "Change", Job: "Frontend engineer", Prompt: prompt, CWD: app.ProjectPath}); err != nil {
			t.Fatal(err)
		}
		list, err := host.Tasks.List(t.Context(), "")
		if err != nil || len(list) != 1 {
			t.Fatalf("%+v %v", list, err)
		}
		return list[0].Task.ID
	}
	id := ask("Add an export.")
	session := filepath.Join(f.root, ".dsh", "agents")
	if text := saved(t, session); strings.Contains(text, "were undone") || strings.Contains(text, "was undone") {
		t.Fatal("told of an undo that did not happen")
	}
	live, err := f.store.Undo(t.Context(), app.ID, second.Build, approvals.Origin{})
	if err != nil || live.Build != first.Build {
		t.Fatalf("%+v %v", live, err)
	}
	if source, _ := os.ReadFile(filepath.Join(app.ProjectPath, "main.js")); string(source) != "totals" {
		t.Fatalf("%s", source)
	}
	if text := saved(t, session); !strings.Contains(text, "While you were working, the last change of this App was undone.") {
		t.Fatal("the agent at work was not told")
	}
	finish()
	eventually(t, "the first work ends", func() bool {
		return strings.Contains(chatSaid(t, f.native, app.Chat), "Totals and dark mode are live.")
	})
	eventually(t, "the App's chat knows of the undo", func() bool {
		return strings.Contains(chatSaid(t, f.native, app.Chat), "build "+second.Build+", was undone")
	})
	if again := ask("Show the year."); again != id {
		t.Fatal("the undo ended the lasting session")
	}
	eventually(t, "the second work ends", func() bool { return strings.Contains(chatSaid(t, f.native, app.Chat), "The export is live.") })

	// What is told comes from the kept builds, so nothing else has to survive a restart.
	for range 2 {
		notes, err := f.chats.notes(noTopic)(t.Context(), tasks.Task{Place: tasks.Place{App: app.ID}})
		if err != nil || !strings.Contains(notes, second.Build) || !strings.Contains(notes, "Read them again before you change anything") {
			t.Fatal(notes, err)
		}
		f.publish(app, "totals and an export") // The undone change still has to stay out.
	}
}

// The app tool is what Kami and the coding agents have. It undoes at once, and what cannot be
// undone waits for a tap, for the agent of the App itself too.
func TestAppToolUndoesAndAsksForWhatCannotBeUndone(t *testing.T) {
	f := newAppChatFixture(t)
	reports := make(chan approvals.Request, 4)
	desk, err := approvals.Open(approvals.Options{Path: filepath.Join(f.root, "approvals.sqlite"), Report: func(_ context.Context, r approvals.Request) error { reports <- r; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = desk.Close(context.Background()) })
	f.store.UseApprovals(desk, nil)
	if err := desk.Start(); err != nil {
		t.Fatal(err)
	}
	var archived []string
	f.native.SaveArchive = func(_ context.Context, id string) error { archived = append(archived, id); return nil }
	app := f.app("Meals", "")
	put := func(id string) {
		t.Helper()
		if _, err := f.store.WriteRecords(t.Context(), app.ID, []apps.RecordMutation{{ChangeID: id, Operation: "put", Collection: "meals", ID: id, Value: json.RawMessage(`{}`)}}); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		t.Helper()
		list, err := f.store.ListRecords(t.Context(), app.ID, "meals", apps.RecordListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	put("1")
	first := f.publish(app, "totals")
	f.publish(app, "dark")
	put("2")
	origin := approvals.Origin{Chat: app.Chat, Task: uuid.NewString()}
	tool := appTool{store: f.store, origin: func() approvals.Origin { return origin }}
	run := func(operation, more string) string {
		t.Helper()
		out, err := tool.Execute(t.Context(), json.RawMessage(`{"operation":"`+operation+`","id":"`+app.ID+`"`+more+`}`))
		if err != nil {
			t.Fatal(operation, err)
		}
		return out
	}
	allow := func(out string) {
		t.Helper()
		var asked apps.AppRequest
		if err := json.Unmarshal([]byte(out), &asked); err != nil || !asked.Pending || asked.Approval.Origin.Chat != origin.Chat || asked.Approval.Task != origin.Task || !strings.Contains(out, approvals.WaitText) {
			t.Fatal(out, err)
		}
		if _, err := desk.Answer(asked.Approval.ID, asked.Approval.Hash, true); err != nil {
			t.Fatal(err)
		}
		select {
		case r := <-reports:
			if r.State != approvals.Done {
				t.Fatalf("%+v", r)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no outcome")
		}
	}
	if out := run("undo", ""); !strings.Contains(out, first.Build) || !strings.Contains(out, "Read them again") {
		t.Fatal(out)
	}
	if out := run("inspect", ""); !strings.Contains(out, `"undoneAt"`) || !strings.Contains(out, `"recordsAt"`) {
		t.Fatal(out)
	}
	out := run("restore_records", `,"build":"`+first.Build+`"`)
	if count() != 2 {
		t.Fatal("the records were replaced without the owner")
	}
	if allow(out); count() != 1 {
		t.Fatal("the records are not those of the copy")
	}
	out = run("delete", "")
	if _, err := f.store.Get(t.Context(), app.ID); err != nil {
		t.Fatal("deleted without the owner", err)
	}
	allow(out)
	if _, err := f.store.Get(t.Context(), app.ID); !errors.Is(err, apps.ErrNotFound) || len(archived) != 1 || archived[0] != app.Chat {
		t.Fatal(err, archived)
	}
	if _, err := tool.Execute(t.Context(), json.RawMessage(`{"operation":"restore_records","id":"`+app.ID+`"}`)); !errors.Is(err, apps.ErrInvalid) {
		t.Fatal(err)
	}
}
