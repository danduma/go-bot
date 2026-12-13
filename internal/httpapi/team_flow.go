package httpapi

import (
	"sort"
	"time"

	"go-bot/internal/team/domain"
)

// A presentation-only projection: neither private mail bodies nor engine
// handles cross this boundary. It adds no journal or subscription of its own.
type teamFlowView struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversationId"`
	From           string    `json:"from"`
	To             string    `json:"to"`
	Kind           string    `json:"kind"`
	State          string    `json:"state"`
	QuestionState  string    `json:"questionState,omitempty"`
	At             time.Time `json:"at"`
}

func publicTeamFlow(st domain.State) []teamFlowView {
	rows := []teamFlowView{}
	linkedPublic := map[string]bool{}
	for _, q := range st.Questions {
		if q.PublicMessageID != "" {
			linkedPublic[q.PublicMessageID] = true
		}
	}
	for _, mail := range st.Mail {
		if st.Conversations[mail.ConversationID].Kind != "group" {
			continue
		}
		kind := map[string]string{"message": "send", "question": "ask", "reply": "reply", "system": "status"}[mail.Kind]
		if kind == "" || mail.From.ID == "" || mail.To == "" {
			continue
		}
		if mail.Kind == "message" && mail.SourcePublicMessageID != "" {
			kind = "handoff"
		}
		if mail.Kind == "reply" && mail.From.Kind == "user" {
			linkedPublic[mail.SourcePublicMessageID] = true
		}
		row := teamFlowView{ID: "mail:" + mail.ID, ConversationID: mail.ConversationID, From: mail.From.ID, To: mail.To, Kind: kind, State: mail.Delivery, At: mail.CreatedAt}
		if run, ok := st.Runs[mail.RunID]; ok && mail.Delivery != "applied" {
			if run.Status == "failed" || run.Status == "cancelled" || run.Status == "unknown" {
				row.State = run.Status
			}
		}
		if q, ok := st.Questions[mail.ID]; ok {
			row.QuestionState = q.State
		}
		rows = append(rows, row)
	}
	type admission struct {
		order domain.Sequence
		state string
	}
	deliveries := map[string]map[string]admission{}
	for _, run := range st.Runs {
		if st.Conversations[run.ConversationID].Kind != "group" || run.SupersededBy != "" {
			continue
		}
		state := "queued"
		if run.Delivery != nil && run.Delivery.Applied {
			state = "applied"
		} else if run.Status == "failed" || run.Status == "cancelled" || run.Status == "unknown" {
			state = run.Status
		}
		for _, id := range run.Triggers {
			if deliveries[id] == nil {
				deliveries[id] = map[string]admission{}
			}
			if old, ok := deliveries[id][run.BotID]; !ok || run.Order >= old.order {
				deliveries[id][run.BotID] = admission{run.Order, state}
			}
		}
	}
	for cid, messages := range st.Messages {
		if st.Conversations[cid].Kind != "group" {
			continue
		}
		for _, message := range messages {
			if linkedPublic[message.ID] {
				continue
			}
			if message.Sender.Kind != "user" {
				if message.Sender.Kind == "bot" || message.Sender.Kind == "coordinator" {
					rows = append(rows, teamFlowView{ID: "public:" + message.ID, ConversationID: cid, From: message.Sender.ID, To: "user", Kind: "post", State: "published", At: message.At})
				}
				continue
			}
			targets := message.Targets
			if len(targets) == 0 {
				targets = []string{domain.CoordinatorID}
			}
			for _, to := range targets {
				state := "queued"
				if delivery, ok := deliveries[message.ID][to]; ok {
					state = delivery.state
				}
				rows = append(rows, teamFlowView{ID: "public:" + message.ID + ":" + to, ConversationID: cid, From: "user", To: to, Kind: "input", State: state, At: message.At})
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].At.Equal(rows[j].At) {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].At.Before(rows[j].At)
	})
	if len(rows) > 120 {
		rows = rows[len(rows)-120:]
	}
	return rows
}
