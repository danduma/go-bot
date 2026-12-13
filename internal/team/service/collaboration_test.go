package service

import (
	"context"
	"testing"
	"time"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
)

func collaborationCallers(t *testing.T) (*Service, Caller, Caller, Caller) {
	t.Helper()
	s, f := setupService(t)
	f.gate = make(chan struct{})
	st, err := s.Create(CreateInput{Name: "Group", Bots: []BotInput{{Name: "产品助手", Identity: "Product", EngineRef: "fake"}, {Name: "Technical Reviewer", Identity: "Technical", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	cid := groupOf(st)
	a, b := "", ""
	for id, bot := range st.Bots {
		if bot.Name == "产品助手" {
			a = id
		} else {
			b = id
		}
	}
	callers := []Caller{}
	err = s.update(st.Team.ID, func(st *domain.State) error {
		for _, id := range []string{domain.CoordinatorID, a, b} {
			binding := domain.Binding{ID: "binding-" + id, BotID: id, ConversationID: cid, Epoch: 1, HistoryStart: 1}
			st.Bindings[binding.ID] = binding
			callers = append(callers, Caller{TeamID: st.Team.ID, ConversationID: cid, ActorID: id, BindingID: binding.ID, Epoch: 1})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, callers[0], callers[1], callers[2]
}

func TestGroupDefaultsToCoordinatorWithoutCreatingPrivateChats(t *testing.T) {
	s, _ := setupService(t)
	st, err := s.Create(CreateInput{Name: "Group", Bots: []BotInput{{Name: "A", Identity: "Free form", EngineRef: "fake"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Conversations) != 1 {
		t.Fatal("creating a member created private chats")
	}
	m, ids, err := s.Post(st.Team.ID, groupOf(st), []domain.Block{{Type: "text", Text: "Coordinate this"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || len(m.Targets) != 0 {
		t.Fatal("ordinary message did not target coordinator", m, ids)
	}
	view := awaitRun(t, s, st.Team.ID, ids[0], "completed")
	if view.Runs[ids[0]].BotID != domain.CoordinatorID {
		t.Fatal("ordinary message was not routed to coordinator")
	}
	if len(view.Messages[groupOf(st)]) != 1 {
		t.Fatal("coordinator private final text leaked into public room")
	}
	var botID string
	for id := range st.Bots {
		botID = id
	}
	first, err := s.CreateDirect(st.Team.ID, botID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateDirect(st.Team.ID, botID)
	if err != nil || first.ID == second.ID {
		t.Fatal("private chats are not independent", err)
	}
}

func TestNormalCompletionDoesNotRequireReplyOrWakeSender(t *testing.T) {
	for _, kind := range []string{"message", "question"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := setupService(t)
			st, err := s.Create(CreateInput{Name: "Group", Bots: []BotInput{{Name: "A", EngineRef: "fake"}}})
			if err != nil {
				t.Fatal(err)
			}
			cid := groupOf(st)
			botID := ""
			for id := range st.Bots {
				botID = id
			}
			caller := Caller{TeamID: st.Team.ID, ConversationID: cid, ActorID: domain.CoordinatorID, BindingID: "coordinator-binding", Epoch: 1}
			if err = s.update(st.Team.ID, func(st *domain.State) error {
				st.Bindings[caller.BindingID] = domain.Binding{ID: caller.BindingID, BotID: caller.ActorID, ConversationID: cid, Epoch: 1}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			var id string
			if kind == "message" {
				mail, err := s.Send(caller, "bot:"+botID, "Work independently")
				if err != nil {
					t.Fatal(err)
				}
				id = mail.ID
			} else {
				question, err := s.Ask(caller, "bot:"+botID, "What did you find?", nil)
				if err != nil {
					t.Fatal(err)
				}
				id = question.ID
			}
			st, _, err = s.Read(caller.TeamID)
			if err != nil {
				t.Fatal(err)
			}
			st = awaitRun(t, s, caller.TeamID, st.Mail[id].RunID, "completed")
			if len(st.Mail) != 1 || len(st.Runs) != 1 {
				t.Fatalf("normal completion sent mail or woke sender: mail=%d runs=%d", len(st.Mail), len(st.Runs))
			}
			if len(st.Messages[cid]) != 1 || st.Messages[cid][0].Sender.ID != botID {
				t.Fatal("member final was not published independently")
			}
			if kind == "question" && st.Questions[id].State != "pending" {
				t.Fatal("normal completion changed an unanswered question")
			}
		})
	}
}

func TestInternalQuestionReplyPrivacyAndEpoch(t *testing.T) {
	s, coordinator, a, b := collaborationCallers(t)
	q, err := s.Ask(a, "coordinator", "Which platform?", []string{"Web", "Mobile"})
	if err != nil {
		t.Fatal(err)
	}
	if q.State != "pending" {
		t.Fatal(q)
	}
	if _, err = s.Reply(b, q.ID, "Web"); enginebridge.Code(err) != "permission_denied" {
		t.Fatal("another member answered a private question", err)
	}
	if _, err = s.Reply(coordinator, q.ID, "Other"); enginebridge.Code(err) != "invalid_input" {
		t.Fatal("invalid choice accepted", err)
	}
	answer, err := s.Reply(coordinator, q.ID, "Web")
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := s.Question(a, q.ID)
	if err != nil || resolved.State != "answered" || resolved.AnswerMessageID != answer.ID {
		t.Fatal(resolved, err)
	}
	if _, err = s.Reply(coordinator, q.ID, "Mobile"); enginebridge.Code(err) != "already_answered" {
		t.Fatal("question was answered twice", err)
	}
	mail, err := s.Inbox(b, 0, "", 100)
	if err != nil || len(mail) != 0 {
		t.Fatal("third member read private correspondence", mail, err)
	}
	st, _, _ := s.Read(a.TeamID)
	if len(st.Messages[a.ConversationID]) != 0 {
		t.Fatal("internal mail became public")
	}
	old := a
	old.Epoch++
	if _, err = s.Send(old, "coordinator", "stale"); enginebridge.Code(err) != "permission_denied" {
		t.Fatal("stale connection accepted", err)
	}
}

func TestQuestionTimeoutResumeAndUserAnswer(t *testing.T) {
	s, coordinator, a, _ := collaborationCallers(t)
	q, err := s.Ask(a, "coordinator", "Need an answer", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	pending, reason, err := s.WaitQuestion(ctx, a, q.ID)
	if err != nil || reason != "timedOut" || pending.State != "pending" {
		t.Fatal(pending, reason, err)
	}
	if _, err = s.Reply(coordinator, q.ID, "Answer"); err != nil {
		t.Fatal(err)
	}
	resolved, reason, err := s.WaitQuestion(context.Background(), a, q.ID)
	if err != nil || reason != "" || resolved.State != "answered" {
		t.Fatal(resolved, reason, err)
	}
	public, err := s.Ask(coordinator, "user", "Choose a platform", []string{"Web", "Mobile"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AnswerQuestion(a.TeamID, public.ID, "Web"); err != nil {
		t.Fatal(err)
	}
	st, _, _ := s.Read(a.TeamID)
	if st.Questions[public.ID].State != "answered" || len(st.Messages[a.ConversationID]) != 2 || st.Messages[a.ConversationID][0].ID != public.PublicMessageID || st.Messages[a.ConversationID][1].Sender.Kind != "user" {
		t.Fatal("user answer not committed with public record")
	}
	if _, err = s.Ask(a, "user", "Bypass coordinator", nil); enginebridge.Code(err) != "permission_denied" {
		t.Fatal(err)
	}
}

func TestPushMailboxCannotBeConsumedAgainAndPostDoesNotBroadcast(t *testing.T) {
	s, coordinator, a, _ := collaborationCallers(t)
	m, err := s.Send(coordinator, "bot:"+a.ActorID, "Do this")
	if err != nil {
		t.Fatal(err)
	}
	mail, err := s.Check(a, false)
	if err != nil || len(mail) != 0 {
		t.Fatal("push and pull raced", mail, err)
	}
	rows, err := s.Inbox(a, 0, m.ID, 10)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	before, _, _ := s.Read(a.TeamID)
	if _, err = s.Publish(coordinator, "Public result", ""); err != nil {
		t.Fatal(err)
	}
	after, _, _ := s.Read(a.TeamID)
	if len(after.Runs) != len(before.Runs) || len(after.Messages[a.ConversationID]) != 1 {
		t.Fatal("post started another agent")
	}
}

func TestFinalMentionStillHandsOffAfterCLIContact(t *testing.T) {
	s, _, a, b := collaborationCallers(t)
	if _, err := s.Send(a, "bot:"+b.ActorID, "Earlier CLI message"); err != nil {
		t.Fatal(err)
	}
	err := s.update(a.TeamID, func(st *domain.State) error {
		before := len(st.Mail)
		targets := enqueueHandoffs(st, domain.Run{BotID: a.ActorID, ConversationID: a.ConversationID}, "@Technical Reviewer please continue", "")
		if len(targets) != 1 || targets[0] != b.ActorID || len(st.Mail) != before+1 {
			t.Fatal("CLI contact suppressed final mention")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestFinalMentionExcludesCodeQuotesSelfAndAmbiguousNames(t *testing.T) {
	st := domain.NewState(domain.Team{ID: "t"})
	st.Bots["a"] = domain.Bot{ID: "a", Name: "A", Active: true}
	st.Bots["b"] = domain.Bot{ID: "b", Name: "Technical Reviewer", Active: true}
	st.Conversations["g"] = domain.Conversation{ID: "g", Kind: "group", BotIDs: []string{"a", "b"}}
	for _, text := range []string{"`@Technical Reviewer`", "```\n@Technical Reviewer\n```", "> @Technical Reviewer", "\"@Technical Reviewer\"", "@A", "mail@Technical Reviewer", "@Technical Reviewers"} {
		if got := handoffTargets(st, "g", "a", text); len(got) != 0 {
			t.Fatal(text, got)
		}
	}
	if got := handoffTargets(st, "g", "a", "@Technical Reviewer please continue"); len(got) != 1 || got[0] != "b" {
		t.Fatal(got)
	}
}

func TestQuestionCancelNotifiesAskerWithoutAnswer(t *testing.T) {
	s, coordinator, _, _ := collaborationCallers(t)
	q, err := s.Ask(coordinator, "user", "Need a choice", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CancelQuestion(coordinator.TeamID, q.ID); err != nil {
		t.Fatal(err)
	}
	result, reason, err := s.WaitQuestion(t.Context(), coordinator, q.ID)
	if err != nil || result.State != "cancelled" || result.Answer != "" || reason != "" {
		t.Fatal(result, reason, err)
	}
	rows, err := s.Inbox(coordinator, 0, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range rows {
		found = found || m.Kind == "system" && m.ReplyTo == q.ID
	}
	if !found {
		t.Fatal("idle asker was not notified")
	}
}

func TestHandledMailDoesNotKeepInterruptingQuestionResume(t *testing.T) {
	s, coordinator, a, _ := collaborationCallers(t)
	q, err := s.Ask(a, "coordinator", "Still pending", nil)
	if err != nil {
		t.Fatal(err)
	}
	mail, err := s.Send(coordinator, "bot:"+a.ActorID, "New context")
	if err != nil {
		t.Fatal(err)
	}
	_, reason, err := s.WaitQuestion(t.Context(), a, q.ID)
	if err != nil || reason != "interruptedByMail" {
		t.Fatal(reason, err)
	}
	if err := s.update(a.TeamID, func(st *domain.State) error {
		m := st.Mail[mail.ID]
		m.Delivery = "applied"
		st.Mail[m.ID] = m
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	pending, reason, err := s.WaitQuestion(ctx, a, q.ID)
	if err != nil || pending.State != "pending" || reason != "timedOut" {
		t.Fatal(pending, reason, err)
	}
}

type sharedFinalSession struct{ enginebridge.Session }

func (sharedFinalSession) Result(context.Context, enginebridge.RunRef) (enginebridge.FinalOutput, error) {
	return enginebridge.FinalOutput{ID: "same-engine-turn", Content: []enginebridge.ContentBlock{{Type: "text", Text: "@Technical Reviewer continue"}}}, nil
}

func TestFinalMentionRecordsTheSameTargetUsedForHandoff(t *testing.T) {
	s, _, a, b := collaborationCallers(t)
	ref := enginebridge.RunRef{Handle: "member-final"}
	err := s.update(a.TeamID, func(st *domain.State) error {
		st.Runs["member-final"] = domain.Run{ID: "member-final", BotID: a.ActorID, ConversationID: a.ConversationID, BindingID: a.BindingID, Epoch: a.Epoch, Status: "admitted", Ref: &ref}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.finish(a.TeamID, "member-final", sharedFinalSession{}, ref); err != nil {
		t.Fatal(err)
	}
	st, _, err := s.Read(a.TeamID)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Messages[a.ConversationID]) != 1 {
		t.Fatal("missing public final")
	}
	message := st.Messages[a.ConversationID][0]
	if len(message.Targets) != 1 || message.Targets[0] != b.ActorID {
		t.Fatal("final mention target was not saved", message.Targets)
	}
	observation := publicObservation(st, a.ConversationID, message)
	if len(observation.Mentions) != 1 || observation.Mentions[0].ID != b.ActorID {
		t.Fatal("final mention did not reach engine input metadata", observation)
	}
	mailFound := false
	for _, mail := range st.Mail {
		if mail.SourcePublicMessageID == message.ID {
			mailFound = true
			if mail.To != b.ActorID || mail.From.ID != a.ActorID {
				t.Fatal("handoff route differs from public mention", mail)
			}
		}
	}
	if !mailFound {
		t.Fatal("final mention did not enqueue a handoff")
	}
}

func TestCoordinatorBoundaryInputsProjectOneFinalHandoff(t *testing.T) {
	s, coordinator, _, b := collaborationCallers(t)
	ref := enginebridge.RunRef{Handle: "engine-input"}
	err := s.update(coordinator.TeamID, func(st *domain.State) error {
		for _, id := range []string{"input-one", "input-two"} {
			st.Runs[id] = domain.Run{ID: id, BotID: coordinator.ActorID, ConversationID: coordinator.ConversationID, BindingID: coordinator.BindingID, Epoch: coordinator.Epoch, Status: "admitted", Ref: &ref}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"input-one", "input-two"} {
		if err := s.finish(coordinator.TeamID, id, sharedFinalSession{}, ref); err != nil {
			t.Fatal(err)
		}
	}
	st, _, err := s.Read(coordinator.TeamID)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, mail := range st.Mail {
		if mail.To == b.ActorID {
			count++
		}
	}
	if count != 1 || len(st.Messages[coordinator.ConversationID]) != 0 {
		t.Fatal("one hidden coordinator final produced multiple handoffs or public text", count)
	}
}

func TestCancelledExecutionDoesNotPublishOrRestartCollaboration(t *testing.T) {
	s, coordinator, _, _ := collaborationCallers(t)
	ref := enginebridge.RunRef{Handle: "engine-input"}
	err := s.update(coordinator.TeamID, func(st *domain.State) error {
		st.Runs["stopped"] = domain.Run{ID: "stopped", BotID: coordinator.ActorID, ConversationID: coordinator.ConversationID, BindingID: coordinator.BindingID, Epoch: coordinator.Epoch, Status: "running", CancelRequested: true, Ref: &ref}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.finish(coordinator.TeamID, "stopped", sharedFinalSession{}, ref); err != nil {
		t.Fatal(err)
	}
	s.notifyExecutionFailure(coordinator.TeamID, "stopped")
	st, _, _ := s.Read(coordinator.TeamID)
	if st.Runs["stopped"].Status != "cancelled" || len(st.Mail) != 0 || len(st.Messages[coordinator.ConversationID]) != 0 {
		t.Fatal("stop generated new collaboration")
	}
}
