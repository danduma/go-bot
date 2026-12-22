package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/store/files"
)

func (s *Service) worker(teamID, cid, botID string, wake <-chan struct{}) {
	stop := s.teamStop(teamID).done
	delay := time.Second
	// Storage can recover, so its failures delay the work instead of ending it.
	retry := func() bool {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		delay = min(2*delay, 30*time.Second)
		select {
		case <-stop:
			return false
		case <-s.ctx.Done():
			return false
		case <-wake:
			return true
		case <-timer.C:
			return true
		}
	}
	for {
		select {
		case <-stop:
			return
		case <-s.ctx.Done():
			return
		case <-wake:
		}
		for s.ctx.Err() == nil {
			st, _, err := s.store.Snapshot(teamID)
			if errors.Is(err, files.ErrNotFound) || errors.Is(err, files.ErrClosed) || err == nil && st.Team.Deleting {
				return
			}
			if err != nil {
				if !retry() {
					return
				}
				continue
			}
			if st.Team.Archived {
				break
			}
			runs := orderedRuns(st, cid, botID)
			if len(runs) == 0 {
				break
			}
			r := runs[0]
			if r.Status == "unknown" && r.Ref == nil && r.Ingress == nil {
				if !r.CancelRequested {
					break
				}
				err = s.update(teamID, func(st *domain.State) error {
					if r := st.Runs[r.ID]; !r.Terminal() {
						st.Runs[r.ID] = requestCancel(r)
					}
					return nil
				})
				if err != nil && !retry() {
					return
				}
				continue
			}
			if r.Status == "submitting" && r.Ref == nil && r.Ingress == nil {
				// Only this worker submits. The engine may hold this input, but its
				// reference was not stored, so it must not be submitted again.
				if s.setFailure(teamID, r.ID, "unknown", "submit", nil, "submission_unconfirmed", "The input submission could not be confirmed.") != nil && !retry() {
					return
				}
				continue
			}
			if err = s.process(teamID, r); err != nil {
				if s.ctx.Err() != nil {
					return
				}
				latest, _, readErr := s.store.Snapshot(teamID)
				current := latest.Runs[r.ID]
				if readErr == nil && current.Terminal() {
					continue
				}
				if readErr != nil || current.Ref == nil && current.Ingress == nil {
					if current.Status == "unknown" {
						break
					}
					if !retry() {
						return
					}
					continue
				}
				// process recorded the operation's specific diagnostic. Preserve it
				// while observing the original run; never resubmit on a read failure.
				if current.Failure == nil {
					_ = s.setFailure(teamID, r.ID, "unknown", "result", err, "result_unavailable", "Execution state or final output is temporarily unavailable.")
				}
				select {
				case <-s.ctx.Done():
					return
				case <-time.After(time.Second):
				}
			} else {
				delay = time.Second
			}
		}
	}
}

func (s *Service) process(teamID string, run domain.Run) error {
	defer s.notifyExecutionFailure(teamID, run.ID)
	var session enginebridge.Session
	var err error
	if run.Ingress != nil && run.Ref == nil {
		session, run, err = s.resolveIngress(teamID, run)
		if err != nil || run.Terminal() {
			return err
		}
	}
	if run.Ref == nil {
		session, run, err = s.prepare(teamID, run.ID)
		if err != nil {
			return err
		}
		if run.Terminal() {
			return nil
		}
	} else {
		session, err = s.openSession(s.ctx, teamID, run.ConversationID, run.BotID, &run.Ref.Session)
		if err != nil {
			_ = s.setFailure(teamID, run.ID, "unknown", "inspect", err, "session_unavailable", "Execution session is unavailable.")
			return err
		}
	}
	if run.Ref == nil {
		return nil
	}
	sub, subErr := session.Subscribe(s.ctx, *run.Ref)
	if subErr == nil && sub.Cancel != nil {
		defer sub.Cancel()
	}
	events := sub.Events
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		st, _, readErr := s.store.Snapshot(teamID)
		if readErr != nil {
			return readErr
		}
		if st.Team.Deleting {
			return context.Canceled
		}
		current := st.Runs[run.ID]
		if current.Terminal() {
			return nil
		}
		if current.CancelRequested {
			// Keep the explicit stop intent until the engine confirms a terminal
			// state, including the brief gap while an inbox input is being claimed.
			_ = session.Cancel(s.ctx, *current.Ref)
		}
		state, inspectErr := session.Inspect(s.ctx, *current.Ref)
		if inspectErr != nil {
			if s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			if err = s.setFailure(teamID, run.ID, "unknown", "inspect", inspectErr, "engine_unavailable", "Execution state could not be read."); err != nil {
				return err
			}
			// This handle can belong to a runtime that has ended. The worker
			// opens the session again before it observes the same run.
			return inspectErr
		} else {
			failure := state.Failure
			if failure != nil {
				failure = enginebridge.Failure(failure, "execution_failed", "The engine failed to complete this request.")
			}
			if state.Execution == "failed" && failure == nil {
				failure = enginebridge.Failure(nil, "execution_failed", "The engine failed to complete this request.")
			}
			if state.Context == "applied" && current.Delivery != nil && !current.Delivery.Applied || state.Execution != current.Status || !sameFailure(current.Failure, failure) || current.Error != "" && failure == nil {
				err = s.update(teamID, func(st *domain.State) error {
					r := st.Runs[run.ID]
					if r.Terminal() {
						return nil
					}
					if state.Context == "applied" && r.Delivery != nil && !r.Delivery.Applied {
						b := st.Bindings[r.BindingID]
						if b.Epoch == r.Epoch {
							b.Cover(r.Delivery.MessageSeqs...)
							st.Bindings[b.ID] = b
							r.Delivery.Applied = true
							for _, id := range r.MailIDs {
								m := st.Mail[id]
								m.Delivery = "applied"
								st.Mail[id] = m
							}
						}
					}
					// Completion and the public final reply are committed together.
					if state.Execution != "completed" {
						r.Status = state.Execution
					}
					r.Failure, r.FailureStage, r.Error = failure, "", ""
					if failure != nil {
						r.FailureStage, r.Error = "execute", failure.Message
					}
					st.Runs[r.ID] = r
					return nil
				})
				if err != nil {
					return err
				}
			}
			if state.Terminal() {
				if state.Execution == "completed" {
					return s.finish(teamID, run.ID, session, *current.Ref)
				}
				return nil
			}
			if state.Execution == "blocked" {
				s.notifyExecutionFailure(teamID, run.ID)
			}
			if _, ok := session.(enginebridge.BoundarySession); ok && state.Context == "applied" {
				for _, next := range orderedRuns(st, current.ConversationID, current.BotID) {
					if next.ID != current.ID && next.Status == "queued" && next.Ref == nil && next.Ingress == nil {
						_, _, _ = s.prepare(teamID, next.ID, true)
						s.notifyExecutionFailure(teamID, next.ID)
					}
				}
			}
		}
	pollWait:
		for {
			select {
			case <-s.ctx.Done():
				return s.ctx.Err()
			case <-ticker.C:
				break pollWait
			case event, ok := <-events:
				if !ok {
					events = nil
				} else if run.BotID != domain.CoordinatorID {
					s.publish(teamID, Event{Type: "live", RunID: run.ID, ConversationID: run.ConversationID, Live: &event})
				}
			}
		}
	}
}

func (s *Service) prepare(teamID, runID string, boundary ...bool) (enginebridge.Session, domain.Run, error) {
	gate := s.lifecycle(teamID)
	gate.RLock()
	defer gate.RUnlock()
	if err := s.update(teamID, func(st *domain.State) error {
		r := st.Runs[runID]
		if r.Terminal() {
			return nil
		}
		r.Status = "preparing"
		st.Runs[runID] = r
		return nil
	}); err != nil {
		return nil, domain.Run{}, err
	}
	st, _, err := s.store.Read(teamID)
	if err != nil {
		return nil, domain.Run{}, err
	}
	run := st.Runs[runID]
	if run.Terminal() {
		return nil, run, nil
	}
	bot, ok := st.Bots[run.BotID]
	if run.BotID == domain.CoordinatorID {
		bot = domain.Bot{ID: domain.CoordinatorID, Name: "Coordinator", Revision: 1, Active: true}
		ok = true
	}
	if !ok || !bot.Active {
		err = s.setError(teamID, runID, "failed", "Bot is unavailable.")
		return nil, run, err
	}
	var binding domain.Binding
	for _, b := range st.Bindings {
		if b.BotID == bot.ID && b.ConversationID == run.ConversationID {
			binding = b
			break
		}
	}
	if binding.ID == "" {
		binding = domain.Binding{ID: uuid.NewString(), BotID: bot.ID, ConversationID: run.ConversationID, Epoch: 1, HistoryStart: 1}
	}
	if bot.ID != domain.CoordinatorID && binding.Session.Handle != "" && binding.Session.EngineRef != bot.EngineRef {
		binding.Epoch++
		binding.Session = enginebridge.SessionRef{}
		binding.CoveredThrough = 0
		binding.CoveredRanges = nil
	}
	created := binding.Session.Handle == ""
	value, contextErr := sessionContext(st, run.ConversationID, bot.ID, s.cliSocket)
	if contextErr != nil {
		return nil, run, contextErr
	}
	var session enginebridge.Session
	if bot.ID == domain.CoordinatorID {
		var existing *enginebridge.SessionRef
		if binding.Session.Handle != "" {
			existing = &binding.Session
		}
		session, err = s.openSessionUnlocked(s.ctx, teamID, run.ConversationID, bot.ID, existing)
		if err == nil {
			binding.Session = session.Ref()
		}
	} else if binding.Session.Handle == "" {
		scope := "team"
		if st.Conversations[run.ConversationID].Kind == "direct" {
			scope = "team-direct"
		}
		session, err = s.bridge.Create(s.ctx, bot.EngineRef, enginebridge.SessionOptions{Workspace: s.workspace(teamID), Scope: scope + ":" + teamID, Context: value, Environment: sessionEnvironment(st, run.ConversationID, bot.ID)})
		if err == nil {
			binding.Session = session.Ref()
		}
	} else {
		session, err = s.openSessionUnlocked(s.ctx, teamID, run.ConversationID, bot.ID, &binding.Session)
	}
	if err != nil {
		if s.ctx.Err() != nil {
			return nil, run, s.ctx.Err()
		}
		_ = s.setFailure(teamID, runID, "failed", "prepare", err, "session_unavailable", "Execution session could not be opened.")
		return nil, run, err
	}
	err = s.update(teamID, func(st *domain.State) error {
		r := st.Runs[runID]
		if r.Terminal() {
			return nil
		}
		st.Bindings[binding.ID] = binding
		r.BindingID = binding.ID
		r.Epoch = binding.Epoch
		if r.Delivery == nil {
			messages := st.Messages[r.ConversationID]
			delivery := domain.Delivery{MessageIDs: []string{}, MessageSeqs: []domain.Sequence{}}
			if len(messages) > 0 {
				delivery.HighWater = messages[len(messages)-1].Seq
			}
			pending := map[domain.Sequence]bool{}
			for _, earlier := range st.Runs {
				if earlier.ID != r.ID && earlier.BindingID == binding.ID && earlier.Epoch == binding.Epoch && !earlier.Terminal() && (earlier.Ref != nil || earlier.Ingress != nil) && earlier.Delivery != nil && !earlier.Delivery.Applied {
					for _, seq := range earlier.Delivery.MessageSeqs {
						pending[seq] = true
					}
				}
			}
			for _, m := range messages {
				if !binding.Covers(m.Seq) && !pending[m.Seq] {
					delivery.MessageIDs = append(delivery.MessageIDs, m.ID)
					delivery.MessageSeqs = append(delivery.MessageSeqs, m.Seq)
				}
			}
			r.Delivery = &delivery
		}
		st.Runs[runID] = r
		return nil
	})
	if err != nil {
		return nil, run, err
	}
	st, _, err = s.store.Read(teamID)
	if err != nil {
		return nil, run, err
	}
	run = st.Runs[runID]
	if run.Terminal() {
		return nil, run, nil
	}
	if created {
		if clientErr := s.configureSession(s.ctx, teamID, run.ConversationID, run.BotID, session); clientErr != nil {
			_ = s.setFailure(teamID, runID, "failed", "prepare", clientErr, "client_unavailable", "Session context or collaboration connection is unavailable.")
			return nil, run, clientErr
		}
	}
	input, err := s.input(teamID, st, run, session)
	if err != nil {
		_ = s.setFailure(teamID, runID, "failed", "prepare", err, "resource_unavailable", "Message attachments could not be prepared.")
		return nil, run, err
	}
	err = s.update(teamID, func(st *domain.State) error {
		r := st.Runs[runID]
		if r.Terminal() {
			return context.Canceled
		}
		r.Status = "submitting"
		st.Runs[runID] = r
		return nil
	})
	if err != nil {
		return nil, run, err
	}
	var ref enginebridge.RunRef
	var ingress *enginebridge.DeliveryRef
	if len(boundary) > 0 && boundary[0] {
		var d enginebridge.DeliveryRef
		d, err = session.(enginebridge.BoundarySession).Deliver(s.ctx, input)
		if err == nil {
			ingress = &d
		}
	} else {
		ref, err = session.Submit(s.ctx, input)
	}
	if err != nil {
		if s.ctx.Err() != nil {
			return nil, run, s.ctx.Err()
		}
		status := "unknown"
		failure := enginebridge.Failure(err, "submission_unconfirmed", "The input submission could not be confirmed.")
		if failure.Rejected {
			status = "failed"
		}
		_ = s.setFailure(teamID, runID, status, "submit", failure, "submission_unconfirmed", "The input submission could not be confirmed.")
		return nil, run, err
	}
	admit := func(st *domain.State) error {
		r := st.Runs[runID]
		if ingress != nil {
			r.Ingress = ingress
		} else {
			r.Ref = &ref
		}
		r.Status = "admitted"
		st.Runs[runID] = r
		return nil
	}
	if err = s.update(teamID, admit); err != nil {
		// The engine holds this input. A second write replays the journal first
		// and stores the only reference to it.
		err = s.update(teamID, admit)
	}
	if err != nil {
		return nil, run, err
	}
	if ingress != nil {
		run.Ingress = ingress
	} else {
		run.Ref = &ref
	}
	run.Status = "admitted"
	return session, run, nil
}

func (s *Service) resolveIngress(teamID string, run domain.Run) (enginebridge.Session, domain.Run, error) {
	session, err := s.openSession(s.ctx, teamID, run.ConversationID, run.BotID, &run.Ingress.Session)
	if err != nil {
		return nil, run, err
	}
	boundary, ok := session.(enginebridge.BoundarySession)
	if !ok {
		return nil, run, enginebridge.NewError("unsupported", "engine cannot inspect boundary delivery")
	}
	for {
		st, _, readErr := s.store.Snapshot(teamID)
		if readErr != nil {
			return nil, run, readErr
		}
		run = st.Runs[run.ID]
		if run.Terminal() {
			return session, run, nil
		}
		if run.CancelRequested {
			_ = boundary.CancelDelivery(s.ctx, *run.Ingress)
		}
		state, inspectErr := boundary.InspectDelivery(s.ctx, *run.Ingress)
		if inspectErr != nil {
			return nil, run, inspectErr
		}
		if state.Execution == "cancelled" || state.Execution == "failed" {
			err = s.update(teamID, func(st *domain.State) error {
				r := st.Runs[run.ID]
				r.Status = state.Execution
				st.Runs[r.ID] = r
				run = r
				return nil
			})
			return session, run, err
		}
		if state.Context == "applied" && state.Run != nil {
			err = s.update(teamID, func(st *domain.State) error {
				r := st.Runs[run.ID]
				r.Ref = state.Run
				r.Status = "admitted"
				st.Runs[r.ID] = r
				run = r
				return nil
			})
			return session, run, err
		}
		select {
		case <-s.ctx.Done():
			return nil, run, s.ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (s *Service) input(teamID string, st domain.State, run domain.Run, session enginebridge.Session) (enginebridge.Input, error) {
	selected := map[string]bool{}
	for _, id := range run.Delivery.MessageIDs {
		selected[id] = true
	}
	input := enginebridge.Input{Observations: []enginebridge.Observation{}}
	for _, m := range st.Messages[run.ConversationID] {
		if !selected[m.ID] {
			continue
		}
		o := publicObservation(st, run.ConversationID, m)
		for _, block := range m.Content {
			o.Content = append(o.Content, enginebridge.ContentBlock{Type: block.Type, Text: block.Text, Resource: block.Resource})
		}
		input.Observations = append(input.Observations, o)
	}
	// A routed message may already be in history or reserved by an earlier
	// in-flight input. Refer to that same message without repeating its body.
	// An explicit user retry replays its original message instead.
	triggers := map[string]bool{}
	for _, id := range run.Triggers {
		triggers[id] = true
	}
	retry := false
	for _, previous := range st.Runs {
		retry = retry || previous.SupersededBy == run.ID
	}
	for _, m := range st.Messages[run.ConversationID] {
		if !triggers[m.ID] || selected[m.ID] {
			continue
		}
		o := publicObservation(st, run.ConversationID, m)
		if retry {
			for _, b := range m.Content {
				if b.Type == "text" {
					o.Content = append(o.Content, enginebridge.ContentBlock{Type: "text", Text: b.Text})
				} else {
					o.Content = append(o.Content, enginebridge.ContentBlock{Type: "text", Text: "Previously attached file: " + b.Resource.Name})
				}
			}
		}
		input.Observations = append(input.Observations, o)
	}
	for _, id := range run.MailIDs {
		m, ok := st.Mail[id]
		if !ok {
			continue
		}
		if m.SourcePublicMessageID != "" && selected[m.SourcePublicMessageID] {
			m.Text = "The message body is already included as public source " + m.SourcePublicMessageID + ". Process this " + m.Kind + " using its sender and reply metadata."
		}
		input.Observations = append(input.Observations, enginebridge.Observation{SourceRef: m.ID, Author: messageAuthor(m.From), Content: []enginebridge.ContentBlock{{Type: "text", Text: mailPrompt(st, m, selected)}}})
	}
	return input, nil
}

func messageAuthor(sender domain.Sender) enginebridge.Author {
	label := sender.Name
	if sender.Kind == "user" {
		label = "User"
	}
	return enginebridge.Author{Kind: sender.Kind, ID: sender.ID, Label: label}
}

func publicObservation(st domain.State, cid string, m domain.Message) enginebridge.Observation {
	o := enginebridge.Observation{SourceRef: m.ID, At: m.At.Format(time.RFC3339Nano), Author: messageAuthor(m.Sender), Content: []enginebridge.ContentBlock{}}
	if st.Conversations[cid].Kind == "group" {
		for _, id := range m.Targets {
			bot := st.Bots[id]
			o.Mentions = append(o.Mentions, enginebridge.Author{Kind: "bot", ID: id, Label: bot.Name})
		}
	}
	return o
}

func (s *Service) finish(teamID, runID string, session enginebridge.Session, ref enginebridge.RunRef) error {
	out, err := session.Result(s.ctx, ref)
	if err != nil {
		_ = s.setFailure(teamID, runID, "unknown", "result", err, "result_unavailable", "Final output could not be read.")
		return err
	}
	content := []domain.Block{}
	for _, block := range out.Content {
		if block.Type == "text" && block.Text != "" {
			content = append(content, domain.Block{Type: "text", Text: block.Text})
		}
	}
	var wakes []string
	err = s.update(teamID, func(st *domain.State) error {
		r := st.Runs[runID]
		if r.Terminal() {
			return nil
		}
		if r.CancelRequested {
			r.Status = "cancelled"
			st.Runs[r.ID] = r
			return nil
		}
		b, ok := st.Bindings[r.BindingID]
		if !ok || b.Epoch != r.Epoch {
			return errors.New("execution binding changed")
		}
		if r.Delivery != nil {
			b.Cover(r.Delivery.MessageSeqs...)
			r.Delivery.Applied = true
		}
		publicID := ""
		duplicateOutput := false
		for _, m := range st.Messages[r.ConversationID] {
			if m.Origin != nil && m.Origin.BindingID == b.ID && m.Origin.Epoch == b.Epoch && m.Origin.OutputID == out.ID {
				duplicateOutput = true
				publicID = m.ID
				break
			}
		}
		for _, previous := range st.Runs {
			if previous.ID != r.ID && previous.BindingID == b.ID && previous.Epoch == b.Epoch && previous.Status == "completed" && previous.OutputID == out.ID {
				duplicateOutput = true
				break
			}
		}
		var finalText strings.Builder
		for _, block := range content {
			if block.Type == "text" {
				finalText.WriteString(block.Text)
				finalText.WriteByte('\n')
			}
		}
		if len(content) > 0 && r.BotID != domain.CoordinatorID && !duplicateOutput {
			bot := st.Bots[r.BotID]
			m := domain.Message{ID: uuid.NewString(), Seq: domain.Sequence(len(st.Messages[r.ConversationID]) + 1), At: time.Now().UTC(), Sender: domain.Sender{Kind: "bot", ID: bot.ID, Name: bot.Name, Title: bot.Title, Revision: bot.Revision}, Content: content, Targets: handoffTargets(*st, r.ConversationID, r.BotID, finalText.String()), ReplyTo: r.Triggers, Origin: &domain.Origin{BindingID: b.ID, Epoch: b.Epoch, RunID: r.ID, Ref: ref, OutputID: out.ID}}
			st.Messages[r.ConversationID] = append(st.Messages[r.ConversationID], m)
			b.Cover(m.Seq)
			publicID = m.ID
		}
		if !duplicateOutput {
			wakes = append(wakes, enqueueHandoffs(st, r, finalText.String(), publicID)...)
		}
		r.Status = "completed"
		r.OutputID = out.ID
		r.Error = ""
		r.Failure, r.FailureStage = nil, ""
		st.Bindings[b.ID] = b
		st.Runs[r.ID] = r
		for _, id := range r.MailIDs {
			m := st.Mail[id]
			m.Delivery = "applied"
			st.Mail[id] = m
		}
		return nil
	})
	if err == nil {
		for _, id := range wakes {
			s.wake(teamID, refConversation(s, teamID, runID), id)
		}
	}
	return err
}

func refConversation(s *Service, teamID, runID string) string {
	st, _, err := s.store.Read(teamID)
	if err != nil {
		return ""
	}
	return st.Runs[runID].ConversationID
}

func (s *Service) openSession(ctx context.Context, teamID, cid, actorID string, ref *enginebridge.SessionRef) (enginebridge.Session, error) {
	gate := s.lifecycle(teamID)
	gate.RLock()
	defer gate.RUnlock()
	return s.openSessionUnlocked(ctx, teamID, cid, actorID, ref)
}

func (s *Service) openSessionUnlocked(ctx context.Context, teamID, cid, actorID string, ref *enginebridge.SessionRef) (enginebridge.Session, error) {
	unlock := s.lockContext(teamID, cid, actorID)
	defer unlock()
	st, _, err := s.store.Read(teamID)
	if err != nil {
		return nil, err
	}
	if st.Team.Deleting {
		return nil, enginebridge.NewError("team_deleting", "Team is being deleted")
	}
	if ref != nil {
		current := false
		for _, binding := range st.Bindings {
			if binding.ConversationID == cid && binding.BotID == actorID && binding.Session == *ref {
				current = true
				break
			}
		}
		if !current {
			return nil, enginebridge.NewError("session_unavailable", "execution binding changed before session configuration")
		}
	}
	value, err := sessionContext(st, cid, actorID, s.cliSocket)
	if err != nil {
		return nil, err
	}
	if actorID == domain.CoordinatorID {
		if s.coordinator == nil {
			return nil, enginebridge.NewError("engine_unavailable", "coordinator runtime is not configured")
		}
		session, err := s.coordinator(ctx, teamID, cid, ref, enginebridge.SessionOptions{Workspace: s.workspace(teamID), Scope: "team-coordinator:" + teamID, Context: value, Environment: sessionEnvironment(st, cid, actorID)})
		if err == nil {
			err = session.UpdateContext(ctx, value)
		}
		return session, err
	}
	if ref == nil {
		return nil, enginebridge.NewError("invalid_input", "member session reference is missing")
	}
	if configured, ok := s.bridge.(enginebridge.ConfiguredGateway); ok {
		return configured.ResumeConfigured(ctx, *ref, value)
	}

	session, err := s.bridge.Resume(ctx, *ref)
	if err == nil {
		err = session.UpdateContext(ctx, value)
	}
	return session, err
}

func (s *Service) setError(teamID, id, status, message string) error {
	return s.update(teamID, func(st *domain.State) error {
		r, ok := st.Runs[id]
		if !ok {
			return files.ErrNotFound
		}
		if r.Terminal() {
			return nil
		}
		r.Status = status
		r.Error = message
		r.Failure, r.FailureStage = nil, ""
		st.Runs[id] = r
		return nil
	})
}

func sameFailure(a, b *enginebridge.Error) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (s *Service) setFailure(teamID, id, status, stage string, cause error, code, message string) error {
	failure := enginebridge.Failure(cause, code, message)
	return s.update(teamID, func(st *domain.State) error {
		r, ok := st.Runs[id]
		if !ok {
			return files.ErrNotFound
		}
		if r.Terminal() {
			return nil
		}
		r.Status, r.Error, r.Failure, r.FailureStage = status, failure.Message, failure, stage
		st.Runs[id] = r
		return nil
	})
}
