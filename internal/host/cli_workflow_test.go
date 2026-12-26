package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"kami/enginebridge"
	"kami/harness/agent"
	"kami/harness/workflow"
	"kami/internal/approvals"
	"kami/internal/cliagents/tasks"
	"kami/internal/hostruntime"
)

// The steps of a duty's workflow are CLI agents, and they ask first when the duty does. In
// the background the duty's turn is over by then, and the owner's own turn can be open.
func TestADutysWorkflowAsksFirst(t *testing.T) {
	const owner, duty = "owner", "duty"
	for name, c := range map[string]struct {
		start      string
		background bool
		open       string // whose turn is open when the second step starts
		change     string // what the owner does with the duty before that
		asks       bool
	}{
		"in the duty's own turn":            {start: duty, asks: true},
		"after the duty's turn":             {start: duty, background: true, asks: true},
		"during a turn of the owner":        {start: duty, background: true, open: owner, asks: true},
		"the duty stopped asking":           {start: duty, background: true, change: "stop asking"},
		"the duty was removed":              {start: duty, background: true, change: "remove", asks: true},
		"the owner's":                       {start: owner, background: true},
		"the owner's, in the foreground":    {start: owner},
		"the owner's, during a duty's turn": {start: owner, background: true, open: duty},
	} {
		t.Run(name, func(t *testing.T) {
			next := make(chan struct{})
			var requests atomic.Int32
			d := newDutyDesk(t, scriptedModel(t, func(number int, _ string) []any {
				requests.Store(int32(number))
				switch number {
				case 1:
					return backgroundCall("workflow", map[string]any{"script": "await agent('Look at the list.'); return await agent('Tidy the list.', {label: 'Tidy'});",
						"meta": map[string]string{"name": "tidy", "description": "Tidy the list"}, "run_in_background": c.background})
				case 3:
					if c.open != "" {
						<-next
					}
				}
				return backgroundText("Noted.")
			}))
			letGo := sync.OnceFunc(func() { close(next) })
			t.Cleanup(letGo) // Otherwise the model's server cannot close after a failure.
			tidy := d.set(t, "Tidy up", true)
			approval := taskApprovals{duties: d.duties, folder: d.folder, requests: d.desk.Get, tasks: new(atomic.Pointer[tasks.Service])}
			source := &cliToolSource{root: d.root, presets: newHostPresetRegistry(), connectors: d.accounts, approvals: approval}
			tape, finish := heldTurn(t, "start", "Tidied.")
			host := openRecordedTasks(t, d.native, d.root, tape, taskHooks{Deliver: deliverTaskNews(d.native, nil), Opened: approval.tasks.Store})
			runtime := d.openChat(t, func(runtime *hostruntime.NativeRuntime) {
				runtime.Factory.Builder = jobBuilder{runtime.Factory.Builder, jobShell{}}
				approval.follow(runtime)
				desk := taskDesk{host: func() *hostCLIAgents { return host }, chat: runtime.Identity.SessionID, workspace: t.TempDir(),
					approval: func(ctx context.Context) tasks.Approval { return approval.ofCall(ctx, runtime) }}
				runtime.Factory.Workflows = desk
				runtime.Factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
					return desk.tools(standardPresetDefinition().Tools), nil
				}
			})
			chat := runtime.Identity.SessionID
			begin := func(who string) {
				t.Helper()
				if who == duty {
					d.remind(t, chat, tidy)
				} else if _, err := runtime.SubmitText(t.Context(), "Begin."); err != nil {
					t.Fatal(err)
				}
			}
			// step waits until a number of steps have begun and the last one runs.
			step := func(count int) tasks.Status {
				t.Helper()
				var list []tasks.Status
				eventually(t, fmt.Sprint("step ", count, " runs"), func() bool {
					var err error
					if list, err = host.Tasks.List(t.Context(), chat); err != nil {
						t.Fatal(err)
					}
					return len(list) == count && list[count-1].State == "running"
				})
				return list[count-1]
			}

			begin(c.start)
			step(1)
			if c.background {
				turnsEnded(t, runtime, 1)
			}
			if c.open != "" {
				begin(c.open)
				eventually(t, "the next turn is open", func() bool { return requests.Load() == 3 && runtime.OpenTurn() != 0 })
			}
			switch c.change {
			case "stop asking":
				d.set(t, "Tidy up", false)
			case "remove":
				if err := d.duties.Remove(t.Context(), "work", tidy.Slug); err != nil {
					t.Fatal(err)
				}
			}
			// The second step has a gate of its own. The first one has its recording open.
			second, finishSecond := heldTurn(t, "start", "Tidied.")
			if err := os.Rename(second, tape); err != nil {
				t.Fatal(err)
			}
			finish()
			task := step(2)
			session, err := host.Engine.ToolSessionFor(t.Context(), enginebridge.SessionRef{Version: enginebridge.Version, EngineRef: "cli", Handle: task.Task.ID})
			if err != nil {
				t.Fatal(err)
			}
			kami, err := (&cliToolCatalog{engine: host.Engine, source: source.tools}).resolve(t.Context(), session.Token)
			if err != nil {
				t.Fatal(err)
			}
			arguments, _ := json.Marshal(deleteItem(1))
			out, err := cliSourceTestTool(t, kami.Tools, "connected_api").Execute(t.Context(), arguments)
			if err != nil || (out == approvals.WaitText) != c.asks {
				t.Fatalf("the change gives %q, %v", out, err)
			}
			finishSecond()
			letGo()
			if c.background {
				turnsEnded(t, runtime, 2)
			} else {
				turnsEnded(t, runtime, 1)
			}
			eventually(t, "the chat is done", func() bool { return runtime.OpenTurn() == 0 })
			if said := chatSaid(t, d.native, chat); strings.Contains(said, "reports (information") {
				t.Fatalf("the chat heard of a step: %s", said)
			}

			if !c.asks {
				d.waiting(t, 0)
				if made := d.web.made(); !slices.Equal(made, []string{"DELETE /api/v1/tasks/1"}) {
					t.Fatalf("changed: %v", made)
				}
				return
			}
			r := d.waiting(t, 1)
			if made := d.web.made(); len(made) != 0 {
				t.Fatalf("changed without asking: %v", made)
			}
			if r.Chat != chat || r.Task != task.Task.ID || r.Duty != tidy.Path || !slices.Equal(r.Duties, []string{tidy.Path}) || !r.AskFirst || task.Task.Description != "Tidy" {
				data, _ := json.Marshal(r)
				t.Fatalf("%s", data)
			}
		})
	}
}

// A step works where the script says, and the script hears where its work is.
func TestAStepWorksInItsOwnWorktree(t *testing.T) {
	native, chat := parentChat(t)
	host := openRecordedTasks(t, native, t.TempDir(), codexTurns(t, "Built."), taskHooks{})
	workspace := t.TempDir()
	for _, arguments := range [][]string{{"init", "-q", "web"}, {"-C", "web", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "first"}} {
		command := exec.Command("git", arguments...)
		command.Dir = workspace
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", arguments, err, out)
		}
	}
	desk := taskDesk{host: func() *hostCLIAgents { return host }, chat: chat, workspace: workspace}
	var id string
	result, err := desk.RunWorkflowChildObserved(t.Context(), chat, "Build it.", workflow.AgentOptions{Label: "Build", CWD: "web", Worktree: true}, func(started string) { id = started })
	if err != nil || !result.Completed {
		t.Fatal(result, err)
	}
	task, ok := host.Tasks.Task(id)
	if !ok || task.Worktree == nil || task.Workspace != task.Worktree.Path {
		t.Fatalf("%+v", task)
	}
	if text, _ := result.Value.(string); !strings.HasPrefix(text, "Built.") || !strings.Contains(text, task.Worktree.Branch) || !strings.Contains(text, task.Worktree.Path) {
		t.Fatalf("the script gets %q", text)
	}
}

func TestAStepsNameFits(t *testing.T) {
	for label, want := range map[string]string{" ": "Workflow step", " Tidy ": "Tidy", strings.Repeat("列", 41): strings.Repeat("列", 41), strings.Repeat("ж", 61): strings.Repeat("ж", 61),
		strings.Repeat("列", 120): strings.Repeat("列", 120), strings.Repeat("列", 121): strings.Repeat("列", 119) + "…"} {
		if name := stepName(label); name != want || utf8.RuneCountInString(name) > 120 {
			t.Errorf("%q is called %q", label, name)
		}
	}
}
