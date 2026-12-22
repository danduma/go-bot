package service

import (
	"go-bot/internal/team/domain"
)

// Notify the sender of actual execution trouble, without calling it a reply
// from the member or fabricating an answer to a pending question.
func (s *Service) notifyExecutionFailure(teamID, runID string) {
	pending := func(st domain.State) bool {
		r, ok := st.Runs[runID]
		return ok && !st.Team.Archived && (r.Status == "failed" || r.Status == "blocked") && r.NotifiedFailure != failureNotice(r)
	}
	// A blocked run is polled until its cause is fixed. Check before the update,
	// which copies and compares the whole Team.
	if st, _, err := s.store.Snapshot(teamID); err == nil && !pending(st) {
		return
	}
	var wakes []string
	var cid string
	err := s.update(teamID, func(st *domain.State) error {
		if !pending(*st) {
			return nil
		}
		r := st.Runs[runID]
		cid = r.ConversationID
		for _, id := range r.MailIDs {
			original := st.Mail[id]
			if original.Kind != "message" && original.Kind != "question" {
				continue
			}
			m := appendMail(st, cid, domain.Sender{Kind: "system", ID: r.BotID, Name: "Execution status"}, original.From.ID, "system", "Execution is "+r.Status+". "+failureMessage(r), id, original.RootPublicMessageID)
			wakes = append(wakes, m.To)
		}
		r.NotifiedFailure = failureNotice(r)
		st.Runs[r.ID] = r
		return nil
	})
	if err == nil {
		for _, id := range wakes {
			s.wake(teamID, cid, id)
		}
	}
}

func failureMessage(r domain.Run) string {
	if r.Failure != nil {
		return r.Failure.Message
	}
	return r.Error
}

func failureNotice(r domain.Run) string { return r.Status + ":" + failureMessage(r) }
