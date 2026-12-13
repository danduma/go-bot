package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/protocol"
	"go-bot/internal/team/store/files"
)

// Caller identifies a current execution binding for in-process Team operations.
type Caller struct {
	TeamID         string          `json:"teamId"`
	ConversationID string          `json:"conversationId"`
	ActorID        string          `json:"actorId"`
	BindingID      string          `json:"bindingId"`
	Epoch          domain.Sequence `json:"epoch"`
}

func actor(st domain.State, id string) (domain.Sender, error) {
	if id == domain.CoordinatorID {
		return domain.Sender{Kind: "coordinator", ID: id, Name: "Coordinator", Revision: 1}, nil
	}
	if id == "user" {
		return domain.Sender{Kind: "user", ID: "user", Name: "User"}, nil
	}
	b, ok := st.Bots[id]
	if !ok || !b.Active {
		return domain.Sender{}, enginebridge.NewError("invalid_input", "member is unavailable")
	}
	return domain.Sender{Kind: "bot", ID: b.ID, Name: b.Name, Title: b.Title, Revision: b.Revision}, nil
}

func validateCaller(st domain.State, c Caller) error {
	room, ok := st.Conversations[c.ConversationID]
	if st.Team.Archived || !ok || room.Kind != "group" {
		return enginebridge.NewError("permission_denied", "group connection is unavailable")
	}
	b, ok := st.Bindings[c.BindingID]
	if !ok || b.ConversationID != c.ConversationID || b.BotID != c.ActorID || b.Epoch != c.Epoch {
		return enginebridge.NewError("permission_denied", "execution connection has expired")
	}
	if c.ActorID != domain.CoordinatorID {
		found := false
		for _, id := range room.BotIDs {
			found = found || id == c.ActorID
		}
		if !found {
			return enginebridge.NewError("permission_denied", "not a current group member")
		}
	}
	_, err := actor(st, c.ActorID)
	return err
}

// ResolveCaller uses a public, globally unique Bot ID to locate the sender's
// current group binding. It does not authenticate a token or hold credentials.
func (s *Service) ResolveCaller(botID string) (Caller, error) {
	teams, err := s.store.List()
	if err != nil {
		return Caller{}, err
	}
	coordinatorTeam, coordinator := strings.CutPrefix(botID, "coordinator:")
	for _, team := range teams {
		if team.Unavailable || coordinator && team.ID != coordinatorTeam {
			continue
		}
		st, _, err := s.store.Read(team.ID)
		if err != nil {
			return Caller{}, err
		}
		actorID := botID
		if coordinator {
			actorID = domain.CoordinatorID
		} else if _, ok := st.Bots[botID]; !ok {
			continue
		}
		for _, binding := range st.Bindings {
			if binding.BotID != actorID || st.Conversations[binding.ConversationID].Kind != "group" {
				continue
			}
			c := Caller{TeamID: team.ID, ConversationID: binding.ConversationID, ActorID: actorID, BindingID: binding.ID, Epoch: binding.Epoch}
			return c, validateCaller(st, c)
		}
	}
	return Caller{}, enginebridge.NewError("invalid_input", "Bot has no current group execution binding")
}

func sessionEnvironment(st domain.State, cid, actorID string) map[string]string {
	if st.Conversations[cid].Kind != "group" {
		return nil
	}
	id := actorID
	if actorID == domain.CoordinatorID {
		id = "coordinator:" + st.Team.ID
	}
	return map[string]string{protocol.BotIDEnvironment: id}
}

func (s *Service) ValidateCaller(c Caller) error {
	st, _, err := s.store.Read(c.TeamID)
	if err != nil {
		return err
	}
	return validateCaller(st, c)
}

type Participant struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
}

func participant(sender domain.Sender) Participant {
	return Participant{Kind: sender.Kind, ID: sender.ID, Name: sender.Name, Title: sender.Title}
}

type Member struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Identity string `json:"identity,omitempty"`
}

type Roster struct {
	TeamID         string      `json:"teamId"`
	ConversationID string      `json:"conversationId"`
	Self           Participant `json:"self"`
	Coordinator    Participant `json:"coordinator"`
	Members        []Member    `json:"members"`
}

func (s *Service) Members(c Caller) (Roster, error) {
	st, _, err := s.store.Read(c.TeamID)
	if err != nil {
		return Roster{}, err
	}
	if err = validateCaller(st, c); err != nil {
		return Roster{}, err
	}
	return groupRoster(st, c.ConversationID, c.ActorID)
}

func groupRoster(st domain.State, cid, actorID string) (Roster, error) {
	self, err := actor(st, actorID)
	if err != nil {
		return Roster{}, err
	}
	coordinator, _ := actor(st, domain.CoordinatorID)
	r := Roster{TeamID: st.Team.ID, ConversationID: cid, Self: participant(self), Coordinator: participant(coordinator), Members: []Member{}}
	for _, id := range st.Conversations[cid].BotIDs {
		if b, ok := st.Bots[id]; ok && b.Active {
			identity := b.Identity
			if b.ID == actorID {
				identity = ""
			}
			r.Members = append(r.Members, Member{ID: b.ID, Name: b.Name, Title: b.Title, Identity: identity})
		}
	}
	sort.Slice(r.Members, func(i, j int) bool { return r.Members[i].ID < r.Members[j].ID })
	return r, nil
}

func target(st domain.State, c Caller, to string) (string, error) {
	to = strings.TrimPrefix(to, "bot:")
	if to == c.ActorID || to == "" {
		return "", enginebridge.NewError("invalid_input", "choose another recipient")
	}
	if to == "user" {
		if c.ActorID != domain.CoordinatorID {
			return "", enginebridge.NewError("permission_denied", "ask the coordinator to contact the user")
		}
		return to, nil
	}
	if _, err := actor(st, to); err != nil {
		return "", err
	}
	if to != domain.CoordinatorID {
		found := false
		for _, id := range st.Conversations[c.ConversationID].BotIDs {
			found = found || id == to
		}
		if !found {
			return "", enginebridge.NewError("invalid_input", "recipient is not a group member")
		}
	}
	return to, nil
}

func validText(text string) error {
	if strings.TrimSpace(text) == "" {
		return enginebridge.NewError("invalid_input", "message text is required")
	}
	if len(text) > 512<<10 {
		return enginebridge.NewError("input_too_large", "message text exceeds 512 KiB")
	}
	return nil
}

func appendMail(st *domain.State, cid string, from domain.Sender, to, kind, text, replyTo, root string) domain.Mail {
	st.Team.NextMail++
	m := domain.Mail{ID: uuid.NewString(), Seq: st.Team.NextMail, ConversationID: cid, From: from, To: to, Kind: kind, Text: text, ReplyTo: replyTo, RootPublicMessageID: root, CreatedAt: time.Now().UTC(), Delivery: "queued"}
	if to != "user" {
		id := enqueue(st, cid, []string{to}, nil)[0]
		r := st.Runs[id]
		r.MailIDs = []string{m.ID}
		st.Runs[id] = r
		m.RunID = id
	} else {
		m.Delivery = "user"
	}
	st.Mail[m.ID] = m
	return m
}

func (s *Service) Send(c Caller, to, text string) (domain.Mail, error) {
	if err := validText(text); err != nil {
		return domain.Mail{}, err
	}
	var m domain.Mail
	err := s.update(c.TeamID, func(st *domain.State) error {
		if err := validateCaller(*st, c); err != nil {
			return err
		}
		recipient, err := target(*st, c, to)
		if err != nil {
			return err
		}
		if recipient == "user" {
			return enginebridge.NewError("invalid_input", "use post or ask to contact the user")
		}
		from, _ := actor(*st, c.ActorID)
		m = appendMail(st, c.ConversationID, from, recipient, "message", text, "", s.rootMessage(*st, c))
		return nil
	})
	if err == nil {
		s.wake(c.TeamID, c.ConversationID, m.To)
	}
	return m, err
}

func (s *Service) rootMessage(st domain.State, c Caller) string {
	var latest domain.Run
	for _, r := range st.Runs {
		if r.ConversationID == c.ConversationID && r.BotID == c.ActorID && r.Epoch == c.Epoch && r.Order > latest.Order && !r.Terminal() {
			latest = r
		}
	}
	if len(latest.Triggers) > 0 {
		return latest.Triggers[0]
	}
	for _, id := range latest.MailIDs {
		if m, ok := st.Mail[id]; ok {
			return m.RootPublicMessageID
		}
	}
	return ""
}

func (s *Service) Ask(c Caller, to, text string, options []string) (domain.Question, error) {
	if err := validText(text); err != nil {
		return domain.Question{}, err
	}
	if len(options) > 16 {
		return domain.Question{}, enginebridge.NewError("invalid_input", "too many answer options")
	}
	seen := map[string]bool{}
	for _, o := range options {
		if strings.TrimSpace(o) == "" || len(o) > 2000 || seen[o] {
			return domain.Question{}, enginebridge.NewError("invalid_input", "invalid answer options")
		}
		seen[o] = true
	}
	if to == "" && c.ActorID != domain.CoordinatorID {
		to = domain.CoordinatorID
	}
	var q domain.Question
	err := s.update(c.TeamID, func(st *domain.State) error {
		if err := validateCaller(*st, c); err != nil {
			return err
		}
		recipient, err := target(*st, c, to)
		if err != nil {
			return err
		}
		from, _ := actor(*st, c.ActorID)
		m := appendMail(st, c.ConversationID, from, recipient, "question", text, "", s.rootMessage(*st, c))
		q = domain.Question{ID: m.ID, ConversationID: c.ConversationID, Asker: c.ActorID, Recipient: recipient, Text: text, Options: append([]string{}, options...), State: "pending", Epoch: c.Epoch, CreatedAt: m.CreatedAt}
		if recipient == "user" {
			public := publishText(st, c.ConversationID, from, text, nil)
			q.PublicMessageID = public.ID
			binding := st.Bindings[c.BindingID]
			binding.Cover(public.Seq)
			st.Bindings[binding.ID] = binding
		}
		st.Questions[q.ID] = q
		return nil
	})
	if err == nil && q.Recipient != "user" {
		s.wake(c.TeamID, c.ConversationID, q.Recipient)
	}
	return q, err
}

func replyMail(st *domain.State, cid, author, id, text string) (domain.Mail, error) {
	original, ok := st.Mail[id]
	if !ok || original.ConversationID != cid {
		return domain.Mail{}, files.ErrNotFound
	}
	if original.To != author {
		return domain.Mail{}, enginebridge.NewError("permission_denied", "only the recipient can answer this message")
	}
	q, isQuestion := st.Questions[id]
	if isQuestion {
		if q.State != "pending" {
			return domain.Mail{}, enginebridge.NewError("already_answered", "this question is no longer pending")
		}
		if len(q.Options) > 0 {
			found := false
			for _, o := range q.Options {
				found = found || o == text
			}
			if !found {
				return domain.Mail{}, enginebridge.NewError("invalid_input", "choose one of the question options")
			}
		}
	}
	from, err := actor(*st, author)
	if err != nil {
		return domain.Mail{}, err
	}
	m := appendMail(st, cid, from, original.From.ID, "reply", text, id, original.RootPublicMessageID)
	if isQuestion {
		q.State = "answered"
		q.Answer = text
		q.AnswerMessageID = m.ID
		st.Questions[id] = q
	}
	return m, nil
}

func (s *Service) Reply(c Caller, id, text string) (domain.Mail, error) {
	if err := validText(text); err != nil {
		return domain.Mail{}, err
	}
	var m domain.Mail
	err := s.update(c.TeamID, func(st *domain.State) error {
		if err := validateCaller(*st, c); err != nil {
			return err
		}
		var err error
		m, err = replyMail(st, c.ConversationID, c.ActorID, id, text)
		return err
	})
	if err == nil {
		s.wake(c.TeamID, c.ConversationID, m.To)
	}
	return m, err
}

func (s *Service) AnswerQuestion(teamID, id, text string) error {
	if err := validText(text); err != nil {
		return err
	}
	var m domain.Mail
	err := s.update(teamID, func(st *domain.State) error {
		q, ok := st.Questions[id]
		if !ok {
			return files.ErrNotFound
		}
		if q.Recipient != "user" {
			return enginebridge.NewError("permission_denied", "this question is not addressed to the user")
		}
		if st.Team.Archived {
			return enginebridge.NewError("permission_denied", "team is archived")
		}
		var err error
		m, err = replyMail(st, q.ConversationID, "user", id, text)
		if err != nil {
			return err
		}
		public := publishText(st, q.ConversationID, domain.Sender{Kind: "user", ID: "user", Name: "User"}, text, []string{q.PublicMessageID})
		m.SourcePublicMessageID = public.ID
		st.Mail[m.ID] = m
		return nil
	})
	if err == nil {
		s.wake(teamID, m.ConversationID, m.To)
	}
	return err
}

func publishText(st *domain.State, cid string, from domain.Sender, text string, reply []string) domain.Message {
	m := domain.Message{ID: uuid.NewString(), Seq: domain.Sequence(len(st.Messages[cid]) + 1), At: time.Now().UTC(), Sender: from, Content: []domain.Block{{Type: "text", Text: text}}, Targets: []string{}, ReplyTo: reply}
	st.Messages[cid] = append(st.Messages[cid], m)
	return m
}

func (s *Service) Publish(c Caller, text, replyTo string) (domain.Message, error) {
	if err := validText(text); err != nil {
		return domain.Message{}, err
	}
	var m domain.Message
	err := s.update(c.TeamID, func(st *domain.State) error {
		if err := validateCaller(*st, c); err != nil {
			return err
		}
		if replyTo != "" {
			found := false
			for _, old := range st.Messages[c.ConversationID] {
				found = found || old.ID == replyTo
			}
			if !found {
				return files.ErrNotFound
			}
		}
		from, _ := actor(*st, c.ActorID)
		var replies []string
		if replyTo != "" {
			replies = []string{replyTo}
		}
		m = publishText(st, c.ConversationID, from, text, replies)
		b := st.Bindings[c.BindingID]
		b.Cover(m.Seq)
		st.Bindings[b.ID] = b
		return nil
	})
	return m, err
}

func (s *Service) Inbox(c Caller, after domain.Sequence, id string, limit int) ([]domain.Mail, error) {
	st, _, err := s.store.Read(c.TeamID)
	if err != nil {
		return nil, err
	}
	if err = validateCaller(st, c); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	out := []domain.Mail{}
	for _, m := range st.Mail {
		if m.ConversationID == c.ConversationID && (m.To == c.ActorID || m.From.ID == c.ActorID) && m.Seq > after && (id == "" || id == m.ID) {
			if q, ok := st.Questions[m.ID]; ok {
				m.QuestionState = q.State
			}
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Service) Check(c Caller, peek bool) ([]domain.Mail, error) {
	var out = []domain.Mail{}
	err := s.update(c.TeamID, func(st *domain.State) error {
		if err := validateCaller(*st, c); err != nil {
			return err
		}
		for _, m := range st.Mail {
			if m.ConversationID == c.ConversationID && m.To == c.ActorID && m.Delivery == "pending" {
				out = append(out, m)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
		if len(out) > 20 {
			out = out[:20]
		}
		if !peek {
			for _, m := range out {
				m.Delivery = "received"
				st.Mail[m.ID] = m
			}
		}
		return nil
	})
	return out, err
}

func (s *Service) Question(c Caller, id string) (domain.Question, error) {
	st, _, err := s.store.Read(c.TeamID)
	if err != nil {
		return domain.Question{}, err
	}
	if err = validateCaller(st, c); err != nil {
		return domain.Question{}, err
	}
	q, ok := st.Questions[id]
	if !ok {
		return q, files.ErrNotFound
	}
	if q.ConversationID != c.ConversationID || q.Asker != c.ActorID {
		return q, enginebridge.NewError("permission_denied", "only the asker can resume this question")
	}
	return q, nil
}

// WaitQuestion subscribes before reading, so an answer cannot race the wait.
func (s *Service) WaitQuestion(ctx context.Context, c Caller, id string) (domain.Question, string, error) {
	events, stop := s.Subscribe(c.TeamID)
	defer stop()
	for {
		q, err := s.Question(c, id)
		if err != nil {
			return q, "", err
		}
		if q.State != "pending" {
			return q, "", nil
		}
		st, _, err := s.store.Read(c.TeamID)
		if err != nil {
			return q, "", err
		}
		questionMail := st.Mail[id]
		for _, m := range st.Mail {
			if m.ConversationID == c.ConversationID && m.To == c.ActorID && m.Seq > questionMail.Seq && m.ReplyTo != id && m.Delivery != "applied" && m.Delivery != "received" {
				return q, "interruptedByMail", nil
			}
		}
		select {
		case <-ctx.Done():
			return q, "timedOut", nil
		case _, ok := <-events:
			if !ok {
				return q, "interruptedByMail", nil
			}
		}
	}
}

func (s *Service) CreateDirect(teamID, botID string) (domain.Conversation, error) {
	var c domain.Conversation
	err := s.update(teamID, func(st *domain.State) error {
		if st.Team.Archived {
			return enginebridge.NewError("invalid_input", "team is archived")
		}
		b, ok := st.Bots[botID]
		if !ok || !b.Active {
			return files.ErrNotFound
		}
		c = domain.Conversation{ID: uuid.NewString(), Kind: "direct", BotID: botID}
		st.Conversations[c.ID] = c
		st.Messages[c.ID] = []domain.Message{}
		return nil
	})
	return c, err
}

func (s *Service) CancelQuestion(teamID, id string) error {
	var cid, asker string
	err := s.update(teamID, func(st *domain.State) error {
		q, ok := st.Questions[id]
		if !ok {
			return files.ErrNotFound
		}
		if q.State == "pending" {
			q.State = "cancelled"
			q.Reason = "Cancelled by user"
			st.Questions[id] = q
			cid, asker = q.ConversationID, q.Asker
			appendMail(st, cid, domain.Sender{Kind: "system", ID: "user", Name: "Question status"}, asker, "system", "The user cancelled question "+q.ID+". Do not treat it as answered.", id, st.Mail[id].RootPublicMessageID)
		}
		return nil
	})
	if err == nil && asker != "" {
		s.wake(teamID, cid, asker)
	}
	return err
}
func (s *Service) StopGroup(teamID, cid string) error {
	actors := map[string]bool{}
	err := s.update(teamID, func(st *domain.State) error {
		c, ok := st.Conversations[cid]
		if !ok || c.Kind != "group" {
			return files.ErrNotFound
		}
		for id, r := range st.Runs {
			if r.ConversationID == cid && !r.Terminal() {
				if r.Ref == nil && r.Ingress == nil {
					r.Status = "cancelled"
				} else {
					r.CancelRequested = true
				}
				st.Runs[id] = r
				actors[r.BotID] = true
			}
		}
		for id, q := range st.Questions {
			if q.ConversationID == cid && q.State == "pending" {
				q.State = "cancelled"
				q.Reason = "Group stopped"
				st.Questions[id] = q
			}
		}
		return nil
	})
	if err == nil {
		for id := range actors {
			s.wake(teamID, cid, id)
		}
	}
	return err
}
