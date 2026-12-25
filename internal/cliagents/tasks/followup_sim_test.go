//go:build sim

package tasks

import (
	"slices"
	"strings"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/harness/workflow"
)

// unsolicited is a turn that the CLI begins by itself when its command has ended.
const unsolicited = `{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-3","item":{"type":"commandExecution","id":"build","command":"make","status":"completed","processId":"77","exitCode":0}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"turn-9"}}}}
`

// interruptedHistory is what a restarted CLI knows when its last turn was cut off.
const interruptedHistory = `{"in":{"id":3,"jsonrpc":"2.0","method":"thread/turns/list","params":"$_"}}
{"out":{"id":3,"result":{"data":[{"id":"turn-3","status":"completed","items":[{"type":"agentMessage","text":"It builds."}]},{"id":"turn-9","status":"interrupted","items":[]}]}}}
`

// A step can leave a command running, and the CLI begins a turn of its own when that ends.
// The workflow is over by then, so a message of the chat belongs to the chat, whether it
// comes before that turn or during it. A turn that began before the message is
// not the chat's news.
func TestAChatGoesOnWithAStepThatLeftACommand(t *testing.T) {
	for _, when := range []string{"before", "during", "during, then a restart"} {
		t.Run(when, func(t *testing.T) {
			now := time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)
			t.Cleanup(clock.Start(now))
			built, commandEnds := gate(t)
			answered, answer := gate(t)
			steps := []string{begin(3), building, end(3, "It builds.")}
			if when == "before" {
				steps = append(steps, begin(4), answered, end(4, "Two."), built, unsolicited, end(9, "The build is done."))
			} else {
				steps = append(steps, built, unsolicited, steered(4, 9), answered, end(9, "Two."))
			}
			root := t.TempDir()
			h := start(t, root, &accounts{recordings: map[string][]string{"first": {session(t, steps...)}}})
			type outcome struct {
				result workflow.Result
				err    error
			}
			done := make(chan outcome, 1)
			go func() {
				result, err := h.script(t.Context(), work(t, "chat"), `return await agent("Build it.");`)
				done <- outcome{result, err}
			}()
			eventually(t, "the step waits for its command", func() bool {
				list, err := h.List(t.Context(), "chat")
				return err == nil && len(list) == 1 && list[0].State == "waiting"
			})
			if err := clock.Advance(t.Context(), now.Add(11*time.Minute), nil); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-done:
				if got.err != nil || got.result.Value != "It builds.\n1 background command(s) are still running." {
					t.Fatalf("%+v, %v", got.result, got.err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("the workflow is stuck")
			}
			id := h.only().Task.ID
			runs := func() int {
				view, err := h.engine.View(t.Context(), h.only().Task.ref(), 0)
				if err != nil {
					t.Fatal(err)
				}
				return len(view.Runs)
			}
			if when != "before" {
				commandEnds()
				eventually(t, "the CLI is in a turn of its own", func() bool { return runs() == 2 && h.state(id) == "running" })
			}
			if err := h.Send(t.Context(), Message{Caller: "chat", ID: id, Text: "And another?"}); err != nil {
				t.Fatal(err)
			}
			applied := func() bool {
				view, err := h.engine.View(t.Context(), h.only().Task.ref(), 0)
				return err == nil && view.Runs[len(view.Runs)-1].State.Context == "applied"
			}
			eventually(t, "the agent has the message", applied)
			if when == "during, then a restart" {
				h.stop()
				if news := h.news(); len(news) != 0 {
					t.Fatalf("the chat was told %+v", news)
				}
				h = start(t, root, &accounts{recordings: map[string][]string{"first": {resumed(t, interruptedHistory, begin(4), end(4, "Two."))}}})
			}
			answer()
			want, notices := []string{"Two."}, 3 // of the step, the CLI's own turn and the message
			switch when {
			case "before":
				// The answer waits for the command. What the CLI does after it is the chat's too.
				eventually(t, "the answer is there", func() bool { return strings.Contains(h.said(id), "Two.") })
				commandEnds()
				want = append(want, "The build is done.")
			case "during, then a restart":
				notices = 2 // The Host before told of the step.
			}
			eventually(t, "all notices are handled", func() bool {
				h.mu.Lock()
				defer h.mu.Unlock()
				count := 0
				for _, event := range h.events {
					if event == "agent.task.completed "+id {
						count++
					}
				}
				return count == notices
			})
			if got := h.answers(); !slices.Equal(got, want) {
				t.Fatalf("the chat hears %q, and the task has %d runs: %s", got, runs(), h.said(id))
			}
		})
	}
}
