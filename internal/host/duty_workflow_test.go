package host

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"kami/internal/hostruntime"
)

// workflowModel has the first turn of a chat start a workflow of one step, which deletes
// item 1. The step waits for step, and the chat's second turn stays open until next.
type workflowModel struct {
	background bool
	step, next chan struct{}
	chat       atomic.Int32 // the chat's own requests
}

func (m *workflowModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	wait := func(gate chan struct{}) {
		select {
		case <-gate:
		case <-r.Context().Done():
		}
	}
	if !strings.Contains(string(body), "Begin.") && !strings.Contains(string(body), "SCHEDULE REMINDER") { // The step sees only its own prompt.
		wait(m.step)
		if strings.Contains(string(body), "function_call_output") {
			backgroundResponse(w, backgroundText("Done."))
			return
		}
		backgroundResponse(w, backgroundCall("connected_api", deleteItem(1)))
		return
	}
	switch m.chat.Add(1) {
	case 1:
		backgroundResponse(w, backgroundCall("workflow", map[string]any{"script": "return await agent('Tidy the list.');",
			"meta": map[string]string{"name": "tidy", "description": "Tidy the list"}, "run_in_background": m.background}))
		return
	case 3:
		wait(m.next)
	}
	backgroundResponse(w, backgroundText("Noted."))
}

// The steps of a workflow are the work of the turn that started it. In the background that
// turn is over, and another one can be open that has nothing to do with it.
func TestADutysWorkflowAsksFirst(t *testing.T) {
	const nothing, owner, duty = "", "owner", "duty"
	for name, c := range map[string]struct {
		start      string // who the workflow is for
		foreground bool
		open       string // whose turn is open while the step works
		change     string // what the owner does with the duty before the step works
		asks       bool
	}{
		"after the duty's turn":             {start: duty, asks: true},
		"during a turn of the owner":        {start: duty, open: owner, asks: true},
		"the duty stopped asking":           {start: duty, change: "stop asking"},
		"the duty was removed":              {start: duty, change: "remove", asks: true},
		"in the duty's own turn":            {start: duty, foreground: true, asks: true},
		"the owner's":                       {start: owner},
		"the owner's, in the foreground":    {start: owner, foreground: true},
		"the owner's, during a duty's turn": {start: owner, open: duty},
	} {
		t.Run(name, func(t *testing.T) {
			model := &workflowModel{background: !c.foreground, step: make(chan struct{}), next: make(chan struct{})}
			server := httptest.NewServer(model)
			t.Cleanup(func() { server.CloseClientConnections(); server.Close() })
			d := newDutyDesk(t, server.URL)
			tidy := d.set(t, "Tidy up", true)
			runtime := d.openChat(t, func(runtime *hostruntime.NativeRuntime) {
				runtime.Factory.Builder = jobBuilder{runtime.Factory.Builder, jobShell{}}
			})
			begin := func(who string) {
				t.Helper()
				if who == duty {
					d.remind(t, runtime.Identity.SessionID, tidy)
				} else if _, err := runtime.SubmitText(t.Context(), "Begin."); err != nil {
					t.Fatal(err)
				}
			}

			begin(c.start)
			if !c.foreground {
				turnsEnded(t, runtime, 1)
			}
			if c.open != nothing {
				begin(c.open)
				eventually(t, "the next turn is open", func() bool { return model.chat.Load() == 3 && runtime.OpenTurn() != 0 })
			} else {
				close(model.next)
			}
			switch c.change {
			case "stop asking":
				d.set(t, "Tidy up", false)
			case "remove":
				if err := d.duties.Remove(t.Context(), "work", tidy.Slug); err != nil {
					t.Fatal(err)
				}
			}
			close(model.step)
			eventually(t, "the step acts", func() bool {
				waiting, err := d.desk.Waiting()
				if err != nil {
					t.Fatal(err)
				}
				return len(waiting)+len(d.web.made()) > 0
			})
			if c.open != nothing {
				close(model.next)
			}
			if c.foreground {
				turnsEnded(t, runtime, 1)
			} else {
				turnsEnded(t, runtime, 2)
			}
			eventually(t, "the chat is done", func() bool { return runtime.OpenTurn() == 0 })

			if !c.asks {
				d.waiting(t, 0)
				if made := d.web.made(); !slices.Equal(made, []string{"DELETE /api/v1/tasks/1"}) {
					t.Fatalf("changed: %v", made)
				}
				return
			}
			if made := d.web.made(); len(made) != 0 {
				t.Fatalf("changed without asking: %v", made)
			}
			r := d.waiting(t, 1)
			if r.Chat != runtime.Identity.SessionID || r.Duty != tidy.Path || !slices.Equal(r.Duties, []string{tidy.Path}) || !r.AskFirst || !strings.Contains(r.Detail, "tasks/1") {
				data, _ := json.Marshal(r)
				t.Fatalf("%s", data)
			}
		})
	}
}
