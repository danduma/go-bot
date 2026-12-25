package host

import (
	sessionformat "kami/harness/session"
	"kami/internal/cliagents/tasks"
	"kami/internal/connectors"
	"kami/internal/topics"
)

// asks is what the background Agent's run is held to: by the tasks whose news it answers,
// and by the news duties it was given. Only the model knows which of its actions are for a
// duty, so one that asks first holds for the whole run. Like sections, it is for tools of
// the Agent's own turn, which the driver waits for.
func (b *backgroundService) asks() tasks.Approval {
	a := b.approvals
	var approval tasks.Approval
	for _, duty := range b.newsDuties {
		if of := a.now(approvalOf(duty)); of.AskFirst {
			approval.Add(of)
		}
	}
	if b.live == nil {
		return approval
	}
	boundary := b.live.Session.TurnBoundary(sessionformat.LiveCut)
	if !boundary.Open {
		return approval
	}
	of := a.ofTurn(b.live.Session.EventsFrom(boundary.OpenTurnStartSeq))
	if of.AskFirst {
		approval.Add(of)
	}
	return approval
}

func approvalOf(duty topics.Duty) tasks.Approval {
	return tasks.Approval{Duties: []string{duty.Path}, AskFirst: duty.AskFirst}
}

// holdBackground is hold for work that has no chat of its own. The owner is asked in the
// chat of the duty's topic, or in the main chat if duties of several topics ask.
func (a taskApprovals) holdBackground(scope *connectors.Scope, of tasks.Approval) {
	if !of.AskFirst {
		return
	}
	a.hold(scope, of)
	if chat := a.duties.Chat(of.Duties); chat != "" {
		scope.Origin.Chat = chat
	}
}
