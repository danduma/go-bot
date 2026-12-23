package nativehost

import (
	"context"
	"strings"
	"sync"

	"kami/enginebridge"
	"kami/harness/interaction"
)

func (s *session) Subscribe(ctx context.Context, ref enginebridge.RunRef) (enginebridge.Subscription, error) {
	if err := s.check(ref); err != nil {
		return enginebridge.Subscription{}, err
	}
	baseline, frames, stop, err := s.runtime.SubscribeAssistantStreamSnapshot()
	if err != nil {
		return enginebridge.Subscription{}, err
	}
	detach := s.runtime.AttachApprovalClient()
	runCtx, cancel := context.WithCancel(ctx)
	var once sync.Once
	cleanup := func() { once.Do(func() { cancel(); stop(); detach() }) }
	out := make(chan enginebridge.LiveEvent, 128)
	go func() {
		defer close(out)
		defer cleanup()
		progress := inputProgress{id: ref.Handle}
		attempts := map[string]uint64{}
		if baseline.ActiveAttempt != nil {
			attempts[baseline.ActiveAttempt.AttemptID] = baseline.ActiveAttempt.Turn
		}
		for {
			select {
			case <-runCtx.Done():
				return
			case frame, ok := <-frames:
				if !ok {
					return
				}
				if progress.turn == 0 {
					if err := progress.refresh(s.runtime); err != nil {
						return
					}
				}
				turn := progress.turn
				if frame.Type == "start" {
					attempts[frame.AttemptID] = frame.Turn
				}
				frameTurn := attempts[frame.AttemptID]
				if frame.Type == "end" {
					delete(attempts, frame.AttemptID)
				}
				if turn == 0 || frameTurn != turn {
					continue
				}
				kind, _ := frame.Chunk["type"].(string)
				text, _ := frame.Chunk["text"].(string)
				event := enginebridge.LiveEvent{}
				switch kind {
				case "text-delta":
					event.Type = "text.delta"
					event.Text = text
				case "reasoning-delta":
					event.Type = "reasoning.delta"
					event.Text = text
				case "tool-call-delta":
					event.Type = "tool.started"
					event.Label, _ = frame.Chunk["name"].(string)
					if event.Label == "" {
						continue
					}
				default:
					continue
				}
				select {
				case out <- event:
				case <-runCtx.Done():
					return
				default:
					return
				}
			}
		}
	}()
	return enginebridge.Subscription{Events: out, Cancel: cleanup}, nil
}
func (s *session) PendingInteractions(ctx context.Context, ref enginebridge.RunRef) ([]enginebridge.Interaction, error) {
	if err := s.check(ref); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pending, err := s.runtime.PendingQuestions()
	if err != nil {
		return nil, err
	}
	out := []enginebridge.Interaction{}
	if len(pending) == 0 {
		return out, nil // The usual answer to a poll needs no history.
	}
	s.mu.Lock()
	progress, err := s.follow(ref.Handle)
	turn := progress.turn
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for _, p := range pending {
		if p.Turn != turn {
			continue
		}
		v := enginebridge.Interaction{ID: p.CallID, Kind: "question", Title: "Question", Questions: []enginebridge.InteractionQuestion{}}
		if p.Approval != nil {
			v.Kind = "approval"
			v.Title = p.Approval.Tool
			v.Detail = p.Approval.Reason + "\n" + p.Approval.Detail
		}
		for _, q := range p.Questions {
			if p.Approval == nil && q.Detail != "" {
				v.Detail = strings.TrimSpace(v.Detail + "\n\n" + q.Detail)
			}
			options := []enginebridge.InteractionOption{}
			for _, o := range q.Options {
				options = append(options, enginebridge.InteractionOption{Label: o.Label, Description: o.Description})
			}
			v.Questions = append(v.Questions, enginebridge.InteractionQuestion{ID: q.ID, Header: q.Header, Text: q.Question, Multiple: q.MultiSelect, Options: options})
		}
		out = append(out, v)
	}
	return out, nil
}
func (s *session) Answer(ctx context.Context, ref enginebridge.RunRef, answer enginebridge.InteractionAnswer) error {
	pending, err := s.PendingInteractions(ctx, ref)
	if err != nil {
		return err
	}
	for _, p := range pending {
		if p.ID != answer.ID {
			continue
		}
		native := interaction.Answer{Answers: []interaction.AnswerItem{}}
		for _, q := range p.Questions {
			values := answer.Answers[q.ID]
			item := interaction.AnswerItem{ID: q.ID, Selected: []string{}}
			custom := []string{}
			for _, v := range values {
				known := false
				for _, o := range q.Options {
					if o.Label == v {
						known = true
						break
					}
				}
				if known {
					item.Selected = append(item.Selected, v)
				} else {
					custom = append(custom, v)
				}
			}
			if len(custom) > 0 {
				text := strings.Join(custom, "\n")
				item.Custom = &text
			}
			native.Answers = append(native.Answers, item)
		}
		return s.runtime.AnswerQuestion(ctx, p.ID, native)
	}
	return enginebridge.NewError("invalid_input", "interaction is not pending for this input")
}
