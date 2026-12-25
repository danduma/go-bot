package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
)

func work(t *testing.T, chat string) Start {
	return Start{Asker: chat, Workspace: t.TempDir(), Job: "Researcher", Description: "Find trains", Prompt: "Find night trains."}
}

func TestTwoTasksOnTwoAccountsRunTogether(t *testing.T) {
	first, openFirst := gate(t)
	second, openSecond := gate(t)
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{
		"first": {session(t, begin(3), first, end(3, "One."))}, "second": {session(t, begin(3), second, end(3, "Two."))}}})
	ctx, cancel := context.WithCancel(t.Context())
	one, err := h.Start(ctx, work(t, "chat"))
	if err != nil {
		t.Fatal(err)
	}
	in := work(t, "chat")
	in.Agent.Account = "second"
	two, err := h.Start(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	cancel() // The chat's turn is over or was stopped. Its tasks go on.
	if one.Agent.Account != "first" || one.Agent.Name != "FIRST" || two.Agent.Account != "second" {
		t.Fatalf("chosen: %+v and %+v", one.Agent, two.Agent)
	}
	eventually(t, "both run", func() bool { return h.state(one.Task.ID) == "running" && h.state(two.Task.ID) == "running" })
	openFirst()
	openSecond()
	eventually(t, "both report", func() bool { return len(h.answers()) == 2 })
	for _, n := range h.news() {
		if n.notice.Parent != "chat" || n.task.Job != "Researcher" || n.task.ID != n.notice.Session.Handle {
			t.Fatalf("told %+v", n)
		}
	}
}

func TestMessagesContinueATaskAndEachResultReachesTheChat(t *testing.T) {
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {session(t, begin(3), end(3, "One."), begin(4), end(4, "Two."))}}})
	h.notes = "Trips are by train."
	task := h.begin(work(t, "chat")).Task
	eventually(t, "the first result", func() bool { return len(h.answers()) == 1 })
	h.mu.Lock()
	h.notes = "Trips are by bus."
	h.mu.Unlock()
	if err := h.Send(t.Context(), Message{Caller: "chat", ID: task.ID, Text: "And in winter?"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the second result", func() bool { return slices.Equal(h.answers(), []string{"One.", "Two."}) })

	if standing := h.accounts.openedWith(t, 0).Context; !strings.Contains(standing, "Researcher") || !strings.Contains(standing, "by train") {
		t.Fatalf("the task began with %q", standing)
	}
	detail, err := h.Read(t.Context(), "chat", task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "completed" || detail.Result == nil || detail.Result.Content[0].Text != "Two." || detail.Agent == nil || detail.Agent.Account != "first" {
		t.Fatalf("read %+v", detail)
	}
	if said := strings.Join(detail.Messages, "\n"); !strings.Contains(said, "Find night trains.") || !strings.Contains(said, "by bus") || !strings.Contains(said, "And in winter?") {
		t.Fatalf("the messages are %q", said)
	}
	for _, call := range []error{
		h.Send(t.Context(), Message{Caller: "other", ID: task.ID, Text: "Stop."}), h.Stop(t.Context(), "other", task.ID),
	} {
		if enginebridge.Code(call) != "invalid_input" {
			t.Fatalf("another chat directed the task: %v", call)
		}
	}
	if list, err := h.List(t.Context(), "other"); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

func TestMessageAndAnswerJoinTheRunningTurn(t *testing.T) {
	hold, open := gate(t)
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{
		"first": {session(t, begin(3), steered(4, 3), steered(5, 3), hold, end(3, "Done."))}}})
	task := h.begin(work(t, "chat")).Task
	eventually(t, "it runs", func() bool { return h.state(task.ID) == "running" })
	if err := h.Send(t.Context(), Message{Caller: "chat", ID: task.ID, Text: "Only direct ones."}); err != nil {
		t.Fatal(err)
	}
	session, err := h.engine.ToolSessionFor(t.Context(), task.ref())
	if err != nil {
		t.Fatal(err)
	}
	if err := h.engine.Ask(t.Context(), session.Run, enginebridge.Interaction{ID: "which", Kind: "question", Title: "Which day?"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the chat hears the question", func() bool {
		return slices.ContainsFunc(h.news(), func(n told) bool { return n.notice.Question != nil && n.notice.Question.ID == "which" })
	})
	if list, err := h.List(t.Context(), "chat"); err != nil || len(list) != 1 || len(list[0].Questions) != 1 {
		t.Fatal(list, err)
	}
	answer := Message{Caller: "chat", ID: task.ID, Text: "Friday", Question: "which"}
	if err := h.Send(t.Context(), answer); err != nil {
		t.Fatal(err)
	}
	if err := h.Send(t.Context(), answer); err == nil {
		t.Fatal("one question was answered twice")
	}
	open()
	eventually(t, "it completes", func() bool { return h.state(task.ID) == "completed" })
}

func TestAStoppedTaskCanGoOn(t *testing.T) {
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{
		"first": {session(t, begin(3), interrupted(4, 3)), resumed(t, begin(3), end(3, "Later."))}}})
	task := h.begin(work(t, "chat")).Task
	eventually(t, "it runs", func() bool { return h.state(task.ID) == "running" })
	if err := h.Stop(t.Context(), "chat", task.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it stops", func() bool { return h.state(task.ID) == "cancelled" })
	eventually(t, "its process ends", func() bool { live, _ := h.accounts.processes(); return live == 0 })
	h.mu.Lock()
	withdrawn := slices.Clone(h.withdrawn)
	h.mu.Unlock()
	if !slices.Equal(withdrawn, []string{task.ID}) {
		t.Fatalf("approvals were withdrawn for %v", withdrawn)
	}
	if err := h.Send(t.Context(), Message{Caller: "chat", ID: task.ID, Text: "Go on."}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it reports", func() bool { return slices.Equal(h.answers(), []string{"Later."}) })
}

func TestDeletingAChatDeletesItsTasksOnly(t *testing.T) {
	root := t.TempDir()
	h := start(t, root, &accounts{recordings: map[string][]string{
		"first": {session(t, begin(3), interrupted(4, 3))}, "second": {session(t, begin(3), end(3, "Done."))}}})
	gone := h.begin(work(t, "chat")).Task
	eventually(t, "it runs", func() bool { return h.state(gone.ID) == "running" })
	in := work(t, "other")
	in.Agent.Account = "second"
	stays := h.begin(in).Task
	kept, err := h.DeleteChat(t.Context(), "chat")
	if err != nil || len(kept) != 0 {
		t.Fatal(kept, err)
	}
	if !missing((cliagents.Folders{Root: root}).Session(gone.ID)) || h.state(gone.ID) != "" {
		t.Fatal("the task of the deleted chat is still there")
	}
	if _, err := os.Stat(gone.Workspace); err != nil {
		t.Fatal("the chat's folder went with its task: ", err)
	}
	eventually(t, "the other completes", func() bool { return h.state(stays.ID) == "completed" })
	if saved, err := readTasks(h.path); err != nil || len(saved) != 1 || saved[0].ID != stays.ID {
		t.Fatal(saved, err)
	}
}

func TestAnAppKeepsOneSessionAcrossRequestsAndRestarts(t *testing.T) {
	hold, open := gate(t)
	root, folder := t.TempDir(), t.TempDir()
	a := &accounts{recordings: map[string][]string{"first": {session(t, begin(3), steered(4, 3), hold, end(3, "Built.")), resumed(t, begin(3), end(3, "Grouped."))}}}
	h := start(t, root, a)
	request := func(asker, prompt string) Start {
		return Start{Asker: asker, Parent: "app-chat", Place: Place{App: "budget", Topic: "travel"}, Workspace: folder, Job: "Researcher", Description: prompt, Prompt: prompt}
	}
	var both [2]Started
	var starting sync.WaitGroup
	for i, asker := range []string{"travel", "main"} {
		starting.Go(func() {
			var err error
			if both[i], err = h.Start(t.Context(), request(asker, "Build it for "+asker)); err != nil {
				t.Error(err)
			}
		})
	}
	starting.Wait()
	if t.Failed() {
		t.FailNow()
	}
	id := both[0].Task.ID
	if both[1].Task.ID != id || both[0].Continued == both[1].Continued {
		t.Fatalf("two requests for an app became %+v", both)
	}
	open()
	eventually(t, "it is built", func() bool { return h.state(id) == "completed" })
	h.stop()

	h = start(t, root, a)
	again := h.begin(request("app-chat", "Group it by day"))
	if !again.Continued || again.Task.ID != id || again.Task.Job != AppJob || again.Task.Place != (Place{App: "budget", Topic: "travel"}) {
		t.Fatalf("the next change went to %+v", again)
	}
	eventually(t, "it is changed", func() bool { return slices.Contains(h.answers(), "Grouped.") })
	if session := a.openedWith(t, 1).SessionID; session != "fixture" {
		t.Fatalf("the CLI went on in %q", session)
	}
	for _, chat := range []string{"travel", "main", "app-chat"} {
		if list, err := h.List(t.Context(), chat); err != nil || len(list) != 1 {
			t.Fatalf("%s sees %+v, %v", chat, list, err)
		}
	}
	limited := request("app-chat", "Look at it")
	limited.ReadOnly = true
	if limits := (Task{Place: limited.Place, Parent: limited.Parent, ReadOnly: true}); again.Task.sameApp(limits) {
		t.Fatal("a chat that may only read would go on in a session that can write")
	}
}

func TestAnotherAgentTakesOverAnAppWithItsHistory(t *testing.T) {
	for name, change := range map[string]func(*host, *Start){
		"the owner asks for it": func(_ *host, in *Start) { in.Agent.Account = "second" },
		"the account cannot be used now": func(h *host, _ *Start) {
			h.accounts.mu.Lock()
			h.accounts.out = map[string]bool{"first": true}
			h.accounts.mu.Unlock()
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{
				"first": {session(t, begin(3), end(3, "Built with euros."))}, "second": {session(t, begin(3), end(3, "Changed."))}}})
			in := work(t, "app-chat")
			in.Place.App = "budget"
			before := h.begin(in).Task
			eventually(t, "it is built", func() bool { return h.state(before.ID) == "completed" })
			change(h, &in)
			after := h.begin(in)
			if after.Continued || after.Task.ID == before.ID || after.Agent.Account != "second" || after.Note == "" {
				t.Fatalf("the app went to %+v", after)
			}
			eventually(t, "it is changed", func() bool { return h.state(after.Task.ID) == "completed" })
			if h.state(before.ID) != "" {
				t.Fatal("the app has two sessions")
			}
			if text := conversation(t, h, after.Task.ID); !strings.Contains(text, "Built with euros.") {
				t.Fatalf("the new agent was told %q", text)
			}
		})
	}
}

// conversation returns the only file with a transcript that a task was given.
func conversation(t *testing.T, h *host, id string) string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(h.Folders.Session(id), "files", "*conversation*"))
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	data, err := os.ReadFile(found[0])
	if err != nil {
		t.Fatal(err)
	}
	detail, err := h.Read(t.Context(), "", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Messages) == 0 || !strings.Contains(detail.Messages[0], found[0]) {
		t.Fatalf("the first message does not name the file: %q", detail.Messages)
	}
	return string(data)
}

func TestTheConversationIsAFileThatCanBeForgotten(t *testing.T) {
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {session(t, begin(3), end(3, "Done."))}}})
	in := work(t, "chat")
	in.Description, in.Conversation = "Gift for Ana", "User: The gift for Ana is a red bicycle."
	task := h.begin(in).Task
	eventually(t, "it completes", func() bool { return h.state(task.ID) == "completed" })
	if text := conversation(t, h, task.ID); text != in.Conversation {
		t.Fatalf("the file says %q", text)
	}
	match := func(text string) bool { return strings.Contains(text, "Ana") }
	found, err := h.engine.MatchSessions(t.Context(), match)
	if err != nil || !slices.Equal(found, []string{task.ID}) {
		t.Fatal(found, err)
	}
	if _, _, err := h.engine.ForgetSessions(t.Context(), found, match); err != nil {
		t.Fatal(err)
	}
	if err := h.Forget(match); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(h.Folders.Session(task.ID), "files", "*")); len(left) != 0 {
		t.Fatalf("still there: %v", left)
	}
	if data, err := os.ReadFile(h.path); err != nil || match(string(data)) {
		t.Fatalf("the list of tasks says %s, %v", data, err)
	}
}

func TestAWorkflowReadsItsResultItself(t *testing.T) {
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {session(t, begin(3), end(3, "Item."))}}})
	in := work(t, "chat")
	in.OneOff = true
	task := h.begin(in).Task
	eventually(t, "it completes", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return slices.Contains(h.events, "agent.task.completed "+task.ID)
	})
	if news := h.news(); len(news) != 0 {
		t.Fatalf("the chat was told %+v", news)
	}
}

func TestAStartThatFailsLeavesNothing(t *testing.T) {
	root := t.TempDir()
	h := start(t, root, &accounts{})
	channel := t.TempDir()
	for name, test := range map[string]struct {
		change func(*Start)
		code   string
	}{
		"nobody can do it":              {func(in *Start) { in.Agent.CLI = "claude" }, driver.SignInNeeded},
		"no prompt":                     {func(in *Start) { in.Prompt = " " }, "invalid_input"},
		"a worktree without a repo":     {func(in *Start) { in.Worktree = true }, "invalid_input"},
		"a worktree for a reader":       {func(in *Start) { in.Worktree, in.ReadOnly = true, true }, "invalid_input"},
		"a channel leaves its folder":   {func(in *Start) { in.Channel, in.Workspace, in.CWD = channel, channel, ".." }, "invalid_input"},
		"a channel writes outside":      {func(in *Start) { in.Channel, in.Workspace, in.AlsoWrite = channel, channel, []string{root} }, "invalid_input"},
		"a reader names a missing path": {func(in *Start) { in.ReadOnly, in.CWD = true, "missing" }, "invalid_input"},
	} {
		in := work(t, "chat")
		test.change(&in)
		if _, err := h.Start(t.Context(), in); enginebridge.Code(err) != test.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if saved, err := readTasks(h.path); err != nil || len(saved) != 0 {
		t.Fatal(saved, err)
	}
	if entries, err := os.ReadDir(h.Folders.Session("")); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	in := work(t, "chat")
	in.CWD = "new/project"
	h.accounts.recordings = map[string][]string{"first": {session(t, begin(3), end(3, "Done."))}}
	if task := h.begin(in).Task; task.Workspace != filepath.Join(in.Workspace, "new", "project") || missing(task.Workspace) {
		t.Fatalf("the owner's new project is in %s", task.Workspace)
	}
}

func TestARestartSettlesWhatStartWasDoing(t *testing.T) {
	root := t.TempDir()
	h := start(t, root, &accounts{recordings: map[string][]string{"first": {session(t, begin(3), end(3, "Done."))}}})
	through := h.begin(work(t, "chat")).Task
	eventually(t, "it completes", func() bool { return h.state(through.ID) == "completed" })
	// The Host stopped after the message was in the journal and before that was noted, and
	// in another start before there was a session.
	if err := h.change(through.ID, func(task *Task) { task.Started = false }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.claim(Task{ID: "5b0f3c52-96a4-4a0e-9d0a-3f6f6e0f7a11", Job: "Researcher", Parent: "chat"}); err != nil {
		t.Fatal(err)
	}
	h.stop()
	h = start(t, root, &accounts{})
	list, err := h.List(t.Context(), "chat")
	if err != nil || len(list) != 1 || list[0].Task.ID != through.ID || !list[0].Task.Started || list[0].State != "completed" {
		t.Fatal(list, err)
	}
	service, err := Open(h.Options)
	if err != nil {
		t.Fatal(err)
	}
	var failure *enginebridge.Error
	if _, err := service.Start(t.Context(), work(t, "chat")); !errors.As(err, &failure) || failure.Code != driver.Unavailable {
		t.Fatalf("a start before the engine is there: %v", err)
	}
}

func TestATaskTellsWhenItsWorkBegins(t *testing.T) {
	const slots = 6 // of the engine
	hold, open := gate(t)
	recordings := []string{}
	for range slots {
		recordings = append(recordings, session(t, begin(3), hold, end(3, "Done.")))
	}
	recordings = append(recordings, session(t, begin(3), end(3, "Last."), begin(4), end(4, "More.")))
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": recordings}})
	told := func(id string) (names []string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, event := range h.events {
			if name, of, _ := strings.Cut(event, " "); of == id {
				names = append(names, strings.TrimPrefix(name, "agent.task."))
			}
		}
		return names
	}
	for range slots {
		id := h.begin(work(t, "chat")).Task.ID
		eventually(t, "the task runs", func() bool { return h.state(id) == "running" })
		eventually(t, "it says so", func() bool { return slices.Equal(told(id), []string{"queued", "started"}) })
	}
	last := h.begin(work(t, "chat")).Task.ID
	if state, names := h.state(last), told(last); state != "queued" || !slices.Equal(names, []string{"queued"}) {
		t.Fatalf("a task that waits for its turn is %s and told %q", state, names)
	}
	open()
	eventually(t, "the last one completes", func() bool { return slices.Equal(told(last), []string{"queued", "started", "completed"}) })
	if err := h.Send(t.Context(), Message{Caller: "chat", ID: last, Text: "More."}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it completes again", func() bool { return h.happened("agent.task.completed "+last) == 2 })
	if h.happened("agent.task.started "+last) != 2 {
		t.Fatalf("it told %q", told(last))
	}
}
