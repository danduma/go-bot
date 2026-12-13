package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
)

func TestTeamFlowExposesDirectionsWithoutBodiesOrPrivateChats(t *testing.T) {
	st := domain.NewState(domain.Team{ID: "team"})
	st.Conversations["group"] = domain.Conversation{ID: "group", Kind: "group", BotIDs: []string{"a", "b"}}
	st.Conversations["direct"] = domain.Conversation{ID: "direct", Kind: "direct", BotID: "a"}
	st.Messages["group"] = []domain.Message{{ID: "input", Seq: 1, Sender: domain.Sender{Kind: "user", ID: "user"}, Content: []domain.Block{{Type: "text", Text: "SECRET_PUBLIC_BODY"}}}, {ID: "result", Seq: 2, Sender: domain.Sender{Kind: "bot", ID: "a"}, Content: []domain.Block{{Type: "text", Text: "SECRET_RESULT_BODY"}}}}
	st.Messages["direct"] = []domain.Message{{ID: "private-message", Seq: 1, Sender: domain.Sender{Kind: "user"}, Content: []domain.Block{{Type: "text", Text: "SECRET_PRIVATE_BODY"}}}}
	st.Runs["r"] = domain.Run{ID: "r", BotID: "coordinator", ConversationID: "group", Triggers: []string{"input"}, Delivery: &domain.Delivery{Applied: true}, Ref: &enginebridge.RunRef{Handle: "SECRET_ENGINE_HANDLE"}}
	st.Mail["send"] = domain.Mail{ID: "send", ConversationID: "group", From: domain.Sender{Kind: "coordinator", ID: "coordinator"}, To: "a", Kind: "message", Text: "SECRET_MAIL_BODY", Delivery: "applied"}
	st.Mail["ask"] = domain.Mail{ID: "ask", ConversationID: "group", From: domain.Sender{Kind: "bot", ID: "a"}, To: "b", Kind: "question", Text: "SECRET_QUESTION_BODY", Delivery: "queued"}
	st.Questions["ask"] = domain.Question{ID: "ask", State: "pending", Text: "SECRET_QUESTION_BODY"}
	st.Mail["reply"] = domain.Mail{ID: "reply", ConversationID: "group", From: domain.Sender{Kind: "bot", ID: "b"}, To: "a", Kind: "reply", Text: "SECRET_REPLY_BODY", Delivery: "applied"}
	st.Mail["handoff"] = domain.Mail{ID: "handoff", ConversationID: "group", From: domain.Sender{Kind: "bot", ID: "a"}, To: "b", Kind: "message", SourcePublicMessageID: "result", Text: "SECRET_HANDOFF_BODY"}
	st.Mail["private-mail"] = domain.Mail{ID: "private-mail", ConversationID: "direct", From: domain.Sender{ID: "a"}, To: "b", Kind: "message", Text: "SECRET_PRIVATE_MAIL"}
	rows := publicTeam(st, 1).Flow
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SECRET_") || strings.Contains(string(raw), "private-message") || strings.Contains(string(raw), "private-mail") {
		t.Fatal("content or private communication leaked", string(raw))
	}
	byID := map[string]teamFlowView{}
	for _, row := range rows {
		byID[row.ID] = row
		if row.ConversationID != "group" {
			t.Fatal("private flow included", row)
		}
	}
	if row := byID["mail:send"]; row.From != "coordinator" || row.To != "a" || row.Kind != "send" {
		t.Fatal(row)
	}
	if row := byID["mail:ask"]; row.From != "a" || row.To != "b" || row.QuestionState != "pending" {
		t.Fatal(row)
	}
	if row := byID["mail:reply"]; row.From != "b" || row.To != "a" || row.Kind != "reply" {
		t.Fatal(row)
	}
	if row := byID["mail:handoff"]; row.Kind != "handoff" {
		t.Fatal(row)
	}
	if row := byID["public:input:coordinator"]; row.State != "applied" {
		t.Fatal(row)
	}
}

func TestTeamFlowDoesNotDoubleCountPublicUserQuestionsAndAnswers(t *testing.T) {
	st := domain.NewState(domain.Team{ID: "team"})
	st.Conversations["group"] = domain.Conversation{ID: "group", Kind: "group"}
	st.Questions["q"] = domain.Question{ID: "q", PublicMessageID: "public-question", State: "answered"}
	st.Messages["group"] = []domain.Message{{ID: "public-question", Seq: 1, Sender: domain.Sender{Kind: "coordinator", ID: "coordinator"}}, {ID: "public-answer", Seq: 2, Sender: domain.Sender{Kind: "user", ID: "user"}}}
	st.Mail["q"] = domain.Mail{ID: "q", ConversationID: "group", From: domain.Sender{ID: "coordinator"}, To: "user", Kind: "question"}
	st.Mail["a"] = domain.Mail{ID: "a", ConversationID: "group", From: domain.Sender{Kind: "user", ID: "user"}, To: "coordinator", Kind: "reply", SourcePublicMessageID: "public-answer"}
	rows := publicTeamFlow(st)
	if len(rows) != 2 {
		t.Fatal("public projection duplicated internal question/answer", rows)
	}
}

func TestTeamFlowKeepsBoundedRecentMetadata(t *testing.T) {
	st := domain.NewState(domain.Team{ID: "team"})
	st.Conversations["group"] = domain.Conversation{ID: "group", Kind: "group"}
	for i := 0; i < 150; i++ {
		st.Messages["group"] = append(st.Messages["group"], domain.Message{ID: fmt.Sprint(i), Seq: domain.Sequence(i + 1), At: time.Unix(int64(i), 0), Sender: domain.Sender{Kind: "user", ID: "user"}})
	}
	rows := publicTeamFlow(st)
	if len(rows) != 120 || rows[0].ID != "public:30:coordinator" || rows[119].ID != "public:149:coordinator" {
		t.Fatal("incorrect metadata window", len(rows))
	}
}
