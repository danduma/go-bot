package tasks

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/harness/workflow"
)

// script runs a workflow whose steps are tasks of the chat.
func (h *host) script(ctx context.Context, in Start, script string) (workflow.Result, error) {
	return workflow.ExecuteRun(ctx, script, nil, workflow.Limits{MaxConcurrentAgents: 20}, workflow.Observer{},
		func(ctx context.Context, prompt string, options workflow.AgentOptions) (workflow.AgentResult, error) {
			in := in
			in.Prompt, in.Worktree = prompt, options.Worktree
			in.Agent = enginebridge.AgentChoice{CLI: options.Agent, Account: options.Account, Model: options.Model, Effort: options.Effort}
			return h.RunStep(ctx, in, options.Schema, nil)
		})
}

// said is everything in the conversation of a step or helper.
func (h *host) said(id string) string {
	h.t.Helper()
	detail, err := h.Read(h.t.Context(), "", id)
	if err != nil {
		h.t.Fatal(err)
	}
	return strings.Join(detail.Messages, "\n")
}

func (h *host) only() Status {
	h.t.Helper()
	list, err := h.List(h.t.Context(), "chat")
	if err != nil || len(list) != 1 {
		h.t.Fatalf("tasks: %+v, %v", list, err)
	}
	return list[0]
}

func (h *host) noProcesses() {
	h.t.Helper()
	eventually(h.t, "all processes are gone", func() bool { live, _ := h.accounts.processes(); return live == 0 })
}

func TestTwentyParallelStepsWaitTheirTurn(t *testing.T) {
	hold, open := gate(t)
	a := &accounts{recordings: map[string][]string{}}
	for i := range 20 {
		account := []string{"first", "second"}[i%2]
		a.recordings[account] = append(a.recordings[account], session(t, begin(3), hold, end(3, "Item.")))
	}
	h := start(t, t.TempDir(), a)
	type outcome struct {
		result workflow.Result
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := h.script(t.Context(), work(t, "chat"),
			`return await parallel(Array.from({length: 20}, (_, i) => () => agent("Item " + i, {agent: "codex", account: i % 2 ? "second" : "first", model: "fast", effort: "high"})));`)
		done <- outcome{result, err}
	}()
	eventually(t, "as many run as the engine lets", func() bool { live, _ := a.processes(); return live == 6 })
	open()
	select {
	case got := <-done:
		values, _ := got.result.Value.([]any)
		if got.err != nil || got.result.AgentsStarted != 20 || len(values) != 20 || slices.ContainsFunc(values, func(v any) bool { return v != "Item." }) {
			t.Fatalf("the workflow gives %+v, %v", got.result, got.err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the workflow is stuck")
	}
	h.noProcesses()
	if _, most := a.processes(); most > 10 {
		t.Fatalf("%d processes ran at once", most)
	}
	first := h.accounts.openedWith(t, 0)
	if first.Effort != "high" || first.Picked.Model != "fast" || !strings.Contains(first.Context, "one step of a workflow") || strings.Contains(first.Context, "ask_kami") {
		t.Fatalf("a step began with %+v", first)
	}
	if news := h.news(); len(news) != 0 {
		t.Fatalf("the chat was told of the items: %+v", news)
	}
}

// building starts a command that goes on when its turn, the first one, has ended.
const building = `{"out":{"method":"item/started","params":{"threadId":"fixture","turnId":"turn-3","item":{"type":"commandExecution","id":"build","command":"make","status":"inProgress","processId":"77"}}}}
`

func TestCancellingAWorkflowStopsItsAgents(t *testing.T) {
	never, _ := gate(t)
	// One is in its turn, another has ended its turn and waits for a command of its own.
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{
		"first":  {session(t, begin(3), interrupted(4, 3))},
		"second": {session(t, begin(3), building, end(3, "It builds."), never)}}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := h.script(ctx, work(t, "chat"), `return await parallel(["first", "second"].map(account => () => agent("Work", {account})));`)
		done <- err
	}()
	states := func() (all []string) {
		list, err := h.List(t.Context(), "chat")
		if err != nil {
			t.Fatal(err)
		}
		for _, status := range list {
			all = append(all, status.State)
		}
		slices.Sort(all)
		return all
	}
	// Waiting is not a result: the workflow goes on.
	eventually(t, "one runs and one waits", func() bool { return slices.Equal(states(), []string{"running", "waiting"}) })
	select {
	case err := <-done:
		t.Fatalf("the workflow took a waiting step for a result: %v", err)
	default:
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the workflow does not end")
	}
	if got := states(); !slices.Equal(got, []string{"cancelled", "cancelled"}) {
		t.Fatalf("its agents are %v", got)
	}
	h.mu.Lock()
	withdrawn := len(h.withdrawn)
	h.mu.Unlock()
	if withdrawn != 2 {
		t.Fatalf("%d tasks took back what they asked the owner", withdrawn)
	}
	h.noProcesses()
}

const counted = `return await agent("Count.", {schema: {type: "object", required: ["count"], properties: {count: {type: "integer"}}}});`

func TestAStepCorrectsItsAnswer(t *testing.T) {
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {
		session(t, begin(3), end(3, "There are two.")), resumed(t, begin(3), end(3, `{"count":"two"}`)), resumed(t, begin(3), end(3, `{"count":2}`))}}})
	result, err := h.script(t.Context(), work(t, "chat"), counted)
	if err != nil || fmt.Sprint(result.Value) != "map[count:2]" {
		t.Fatalf("%+v, %v", result, err)
	}
	said := h.said(h.only().Task.ID)
	for _, want := range []string{"Count.", `"count":{"type":"integer"}`, "not one JSON value", "/count"} {
		if !strings.Contains(said, want) {
			t.Fatalf("the agent never saw %q: %s", want, said)
		}
	}
	h.noProcesses()
}

func TestAStepGivesUpAfterTwoCorrections(t *testing.T) {
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {
		session(t, begin(3), end(3, "Two.")), resumed(t, begin(3), end(3, "Two!")), resumed(t, begin(3), end(3, `{"count":"two"}`))}}})
	_, err := h.script(t.Context(), work(t, "chat"), counted)
	if err == nil || !strings.Contains(err.Error(), "does not match the schema") || !strings.Contains(err.Error(), "/count") {
		t.Fatalf("the script gets %v", err)
	}
	// A fourth process would have no recording.
	if live := h.said(h.only().Task.ID); strings.Count(live, "Answer again") != 2 {
		t.Fatalf("the agent was told %s", live)
	}
	h.noProcesses()
}

// A step that fails is null in the script, and a step that nobody can do ends the workflow.
func TestAStepThatFails(t *testing.T) {
	failed := `{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-3","status":"failed","error":{"message":"The model is overloaded."}}}}}
`
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {session(t, begin(3), failed)}}})
	result, err := h.script(t.Context(), work(t, "chat"), `return {answer: await agent("Work")};`)
	if err != nil || fmt.Sprint(result.Value) != "map[answer:<nil>]" {
		t.Fatalf("%+v, %v", result, err)
	}
	if status := h.only(); status.State != "failed" || !strings.Contains(status.Failure.Message, "overloaded") {
		t.Fatalf("%+v", status)
	}
	if _, err := h.script(t.Context(), work(t, "chat"), `return await agent("Work", {agent: "claude"});`); err == nil || !strings.Contains(err.Error(), "nobody is signed in") {
		t.Fatal(err)
	}
}

// A workflow lives in the Host's memory. After a restart nobody reads what its steps do.
func TestARestartStopsTheStepsOfAWorkflow(t *testing.T) {
	never, _ := gate(t)
	root := t.TempDir()
	h := start(t, root, &accounts{recordings: map[string][]string{"first": {session(t, begin(3), never)}}})
	in := work(t, "chat")
	in.OneOff = true
	step := h.begin(in).Task
	eventually(t, "it runs", func() bool { return h.state(step.ID) == "running" })
	h.stop()
	h = start(t, root, &accounts{recordings: map[string][]string{"first": {resumed(t, never)}}})
	if state := h.state(step.ID); state != "cancelled" {
		t.Fatalf("the step is %s", state)
	}
	h.noProcesses()
}

// Its chat can go on with a step when the workflow is over, and then hears the outcome.
func TestAChatGoesOnWithAStep(t *testing.T) {
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {
		session(t, begin(3), end(3, "One.")), resumed(t, begin(3), end(3, "Two."))}}})
	if result, err := h.script(t.Context(), work(t, "chat"), `return await agent("Work");`); err != nil || result.Value != "One." {
		t.Fatal(result, err)
	}
	if err := h.Send(t.Context(), Message{Caller: "chat", ID: h.only().Task.ID, Text: "And another?"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the chat hears it", func() bool { return slices.Equal(h.answers(), []string{"Two."}) })
}

// What the chat says between an answer and its correction is part of the step, and so is
// every correction after it. The chat hears of none of them.
func TestAMessageBeforeACorrectionStaysInTheStep(t *testing.T) {
	ended, open := gate(t)
	h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {
		session(t, begin(3), ended, end(3, "One.")), resumed(t, begin(3), end(3, "Two.")), resumed(t, begin(3), end(3, `{"count":2}`)),
		resumed(t, begin(3), end(3, "Three."))}}})
	type outcome struct {
		result workflow.Result
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := h.script(t.Context(), work(t, "chat"), counted)
		done <- outcome{result, err}
	}()
	eventually(t, "the step runs", func() bool {
		list, err := h.List(t.Context(), "chat")
		return err == nil && len(list) == 1 && list[0].State == "running"
	})
	id := h.only().Task.ID
	h.Service.mu.Lock()
	e := h.tasks[id]
	h.Service.mu.Unlock()
	if err := e.hold(t.Context()); err != nil {
		t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() { sent <- h.Send(t.Context(), Message{Caller: "chat", ID: id, Text: "Count two."}) }()
	// The message is first in line, before the workflow has the answer.
	waiting := func(count int) func() bool {
		return func() bool {
			stacks := make([]byte, 1<<20)
			return strings.Count(string(stacks[:runtime.Stack(stacks, true)]), "tasks.(*entry).hold(") == count
		}
	}
	eventually(t, "the message waits", waiting(1))
	open()
	eventually(t, "the workflow waits", waiting(2))
	e.release()
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if got := <-done; got.err != nil || fmt.Sprint(got.result.Value) != "map[count:2]" {
		t.Fatalf("%+v, %v", got.result, got.err)
	}
	if asked := strings.Count(h.said(id), "Answer again"); asked != 1 {
		t.Fatalf("%d corrections: %s", asked, h.said(id))
	}
	// The next message is the chat's own.
	if err := h.Send(t.Context(), Message{Caller: "chat", ID: id, Text: "And another?"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "all notices are handled", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(slices.DeleteFunc(slices.Clone(h.events), func(event string) bool { return event != "agent.task.completed "+id })) == 4
	})
	if got := h.answers(); !slices.Equal(got, []string{"Three."}) {
		t.Fatalf("the chat hears %q", got)
	}
}

// The engine can still have to tell of a step when its chat already goes on with it. What
// the workflow has read stays out of the chat, also when a restart comes in between.
func TestALateNoticeOfAStepStaysWithTheWorkflow(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart %v", restart), func(t *testing.T) {
			root := t.TempDir()
			h := start(t, root, &accounts{recordings: map[string][]string{"first": {
				session(t, begin(3), end(3, "One.")), resumed(t, begin(3), end(3, "Two."))}}})
			sent := make(chan struct{})
			h.mu.Lock()
			h.late = func(ctx context.Context) error {
				if restart {
					return errors.New("the chat cannot be reached")
				}
				select {
				case <-sent:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			h.mu.Unlock()
			if result, err := h.script(t.Context(), work(t, "chat"), `return await agent("Work");`); err != nil || result.Value != "One." {
				t.Fatal(result, err)
			}
			id := h.only().Task.ID
			if err := h.Send(t.Context(), Message{Caller: "chat", ID: id, Text: "And another?"}); err != nil {
				t.Fatal(err)
			}
			close(sent)
			if restart {
				eventually(t, "it has done both", func() bool { return strings.Contains(h.said(id), "Two.") && h.state(id) == "completed" })
				h.stop()
				if news := h.news(); len(news) != 0 {
					t.Fatalf("the chat was told %+v", news)
				}
				h = start(t, root, &accounts{})
			}
			eventually(t, "both notices are handled", func() bool {
				h.mu.Lock()
				defer h.mu.Unlock()
				return len(slices.DeleteFunc(slices.Clone(h.events), func(event string) bool { return event != "agent.task.completed "+id })) == 2
			})
			if got := h.answers(); !slices.Equal(got, []string{"Two."}) {
				t.Fatalf("the chat hears %q", got)
			}
		})
	}
}
