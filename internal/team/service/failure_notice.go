package service

import (
	"go-bot/internal/team/domain"
)

// Notify the sender of actual execution trouble, without calling it a reply
// from the member or fabricating an answer to a pending question.
func (s *Service) notifyExecutionFailure(teamID, runID string) {
	var wakes []string
	var cid string
	err := s.update(teamID, func(st *domain.State) error {
		r, ok := st.Runs[runID]
		if !ok || st.Team.Archived || r.Status != "failed" && r.Status != "blocked" {
			return nil
		}
		message := r.Error
		if r.Failure != nil {
			message = r.Failure.Message
		}
		key := r.Status + ":" + message
		if r.NotifiedFailure == key {
			return nil
		}
		cid = r.ConversationID
		for _, id := range r.MailIDs {
			original := st.Mail[id]
			if original.Kind != "message" && original.Kind != "question" {
				continue
			}
			m := appendMail(st, cid, domain.Sender{Kind: "system", ID: r.BotID, Name: "Execution status"}, original.From.ID, "system", "Execution is "+r.Status+". "+message, id, original.RootPublicMessageID)
			wakes = append(wakes, m.To)
		}
		r.NotifiedFailure = key
		st.Runs[r.ID] = r
		return nil
	})
	if err == nil {
		for _, id := range wakes {
			s.wake(teamID, cid, id)
		}
	}
}
