package host

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync/atomic"

	"kami/harness/jobs"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/approvals"
	"kami/internal/cliagents/tasks"
	"kami/internal/connectors"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

// backgroundDuty names the background Agent's own work, which is no duty of the owner's.
const backgroundDuty = "background"

// taskApprovals works out what the duties behind a piece of work ask for, so that a duty
// that wants the owner asked first also gets that from the agents it gives work to.
type taskApprovals struct {
	duties *topics.Duties
	folder *memory.Folder
	tasks  *atomic.Pointer[tasks.Service] // empty while there are no CLI agents
	// requests finds what the owner was asked, by the id that its outcome has as a message.
	requests func(id string) (approvals.Request, error)
}

// hold puts work for duties under what they ask for, and names the first duty that asks.
// The others are kept too: the owner can change that one before the outcome.
func (a taskApprovals) hold(scope *connectors.Scope, of tasks.Approval) {
	if len(of.Duties) == 0 {
		return
	}
	scope.Origin.Duties = of.Duties
	scope.Origin.Duty, scope.Origin.AskFirst, scope.AskFirst = of.Duties[0], of.AskFirst, of.AskFirst
	if !of.AskFirst {
		return
	}
	i := slices.IndexFunc(of.Duties, func(path string) bool { return a.duties.AskFirst([]string{path}) })
	if i < 0 {
		i = slices.IndexFunc(of.Duties, a.gone)
	}
	if i > 0 {
		scope.Origin.Duty = of.Duties[i]
	}
}

// gone tells whether the note of a duty cannot be read any more.
func (a taskApprovals) gone(path string) bool {
	_, err := a.folder.Read(path)
	return err != nil
}

// ofTask is what holds for a task now.
func (a taskApprovals) ofTask(id string) tasks.Approval {
	if a.tasks == nil || a.tasks.Load() == nil {
		return tasks.Approval{}
	}
	task, _ := a.tasks.Load().Task(id)
	return a.now(task.Approval)
}

// ofRequest is what holds for the work that goes on after the outcome of a request. The
// message can also be other news, which has no request.
func (a taskApprovals) ofRequest(id string) tasks.Approval {
	request, err := a.requests(id)
	if err != nil && !errors.Is(err, approvals.ErrNotFound) {
		slog.Error("look for the duty behind an outcome", "request", id, "error", err)
	}
	paths := request.Duties
	if len(paths) == 0 && request.Duty != "" && request.Duty != backgroundDuty {
		paths = []string{request.Duty} // Saved before requests kept all of them.
	}
	return a.now(tasks.Approval{Duties: paths, AskFirst: request.AskFirst})
}

// now brings what was saved up to date. The owner can change a duty while its work goes on.
// If the duty's note is gone, what it asked for when it gave the work still counts.
func (a taskApprovals) now(approval tasks.Approval) tasks.Approval {
	if len(approval.Duties) > 0 {
		approval.AskFirst = a.duties.AskFirst(approval.Duties) || approval.AskFirst && slices.ContainsFunc(approval.Duties, a.gone)
	}
	return approval
}

// carried is what a message takes along of this, or nil if there is nothing.
func carried(approval tasks.Approval) json.RawMessage {
	if len(approval.Duties) == 0 {
		return nil
	}
	data, _ := json.Marshal(approval) // Strings and a bool.
	return data
}

// follow has the background jobs that a chat starts take along what holds for their turn.
func (a taskApprovals) follow(runtime *hostruntime.NativeRuntime) {
	runtime.JobApproval = func() json.RawMessage { return carried(a.ofTurn(runtime.OpenTurnEvents())) }
}

// ofCall is for what a chat does under ctx. The steps of a background workflow are the work
// of the turn that started it, whether or not another one is open by now.
func (a taskApprovals) ofCall(ctx context.Context, runtime *hostruntime.NativeRuntime) tasks.Approval {
	saved, background := jobs.Approval(ctx)
	if !background {
		return a.ofTurn(runtime.OpenTurnEvents())
	}
	var approval tasks.Approval
	_ = json.Unmarshal(saved, &approval) // What carried made, or nothing.
	return a.now(approval)
}

// ofTurn is for a turn of a chat: from the duties it was started for, from what its messages
// take along, from the tasks whose news it answers, and from the requests whose outcome it
// hears.
func (a taskApprovals) ofTurn(events []sessionformat.Event) tasks.Approval {
	var approval tasks.Approval
	approval.Add(tasks.Approval{Duties: remindedDuties(a.duties, events)})
	approval.AskFirst = a.duties.AskFirst(approval.Duties)
	for _, event := range events {
		var message struct {
			ID     string `json:"id"`
			Source struct {
				Kind     string         `json:"kind"`
				Sender   string         `json:"senderSessionId"`
				Approval tasks.Approval `json:"approval"`
			} `json:"source"`
		}
		if event.Type != "user/message" || json.Unmarshal(event.Data, &message) != nil {
			continue
		}
		approval.Add(a.now(message.Source.Approval))
		if message.Source.Kind != "agent-message" {
			continue
		}
		for _, of := range []tasks.Approval{a.ofTask(message.Source.Sender), a.ofRequest(message.ID)} {
			approval.Add(of)
		}
	}
	return approval
}
