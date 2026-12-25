//go:build sim

package tasks

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kami/harness/clock"
	"kami/harness/workflow"
)

// A step may leave a command running. After ten quiet minutes its answer counts, and what
// the engine says about the command is not part of that answer.
func TestAStepLeavesACommandRunning(t *testing.T) {
	const valid = `{"count":2}`
	for _, test := range []struct {
		name    string
		answers []string // each is given in a turn of its own
		problem string
	}{
		{"valid at once", []string{valid}, ""},
		{"valid after two corrections", []string{"Two.", `{"count":"two"}`, valid}, ""},
		{"never valid", []string{"Two.", "Two!", `{"count":"two"}`}, "/count"},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)
			t.Cleanup(clock.Start(now))
			advance := func(d time.Duration) {
				t.Helper()
				now = now.Add(d)
				if err := clock.Advance(t.Context(), now, nil); err != nil {
					t.Fatal(err)
				}
			}
			never, _ := gate(t)
			steps := []string{begin(3), building, end(3, test.answers[0])}
			for i, answer := range test.answers[1:] {
				steps = append(steps, begin(4+i), end(4+i, answer))
			}
			h := start(t, t.TempDir(), &accounts{recordings: map[string][]string{"first": {session(t, append(steps, never)...)}}})
			type outcome struct {
				result workflow.Result
				err    error
			}
			done := make(chan outcome, 1)
			go func() {
				result, err := h.script(t.Context(), work(t, "chat"), counted)
				done <- outcome{result, err}
			}()
			for i, answer := range test.answers {
				eventually(t, fmt.Sprintf("answer %d waits for the command", i+1), func() bool {
					list, err := h.List(t.Context(), "chat")
					return err == nil && len(list) == 1 && list[0].State == "waiting" &&
						strings.Count(h.said(list[0].Task.ID), "Assistant: ") == i+1
				})
				advance(9 * time.Minute)
				if state := h.only().State; state != "waiting" {
					t.Fatalf("%s was taken for a result after nine minutes: the step is %s", answer, state)
				}
				select {
				case got := <-done:
					t.Fatalf("the workflow did not wait: %+v, %v", got.result, got.err)
				default:
				}
				advance(2 * time.Minute)
			}
			var got outcome
			select {
			case got = <-done:
			case <-time.After(15 * time.Second):
				t.Fatalf("the workflow is stuck: %s", h.said(h.only().Task.ID))
			}
			if test.problem == "" && (got.err != nil || fmt.Sprint(got.result.Value) != "map[count:2]") {
				t.Fatalf("%+v, %v", got.result, got.err)
			}
			if test.problem != "" && (got.err == nil || !strings.Contains(got.err.Error(), test.problem)) {
				t.Fatalf("the script gets %v", got.err)
			}
			id := h.only().Task.ID
			if asked := strings.Count(h.said(id), "Answer again"); asked != len(test.answers)-1 {
				t.Fatalf("%d corrections: %s", asked, h.said(id))
			}
			detail, err := h.Read(t.Context(), "chat", id)
			if err != nil {
				t.Fatal(err)
			}
			want := test.answers[len(test.answers)-1] + "\n1 background command(s) are still running."
			if detail.Result == nil || detail.Result.Content[0].Text != want {
				t.Fatalf("read_agent shows %+v", detail.Result)
			}
		})
	}
}
