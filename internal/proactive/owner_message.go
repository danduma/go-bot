package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"kami/harness/clock"
	sessionformat "kami/harness/session"
)

// OwnerMessage is something the owner should hear. It waits in the State until it is in
// every chat it belongs in, so a stop in between neither loses nor repeats it.
type OwnerMessage struct {
	ID        string  `json:"id"` // the same in the topic and in the main chat
	Text      string  `json:"text"`
	Topic     string  `json:"topic,omitempty"`
	Duty      string  `json:"duty,omitempty"` // the path of the duty whose result this is
	Important bool    `json:"important"`
	Chance    float64 `json:"chance"` // that the owner would want to know
	Reason    string  `json:"reason"`

	// The Host sets the rest. Chat is where the message itself goes, and empty for the main
	// chat. An important one gets a line in the main chat afterwards, linked to Reply.
	Chat       string                     `json:"chat,omitempty"`
	TopicTitle string                     `json:"topicTitle,omitempty"`
	Approval   json.RawMessage            `json:"approval,omitempty"`
	Reply      *sessionformat.MessageLink `json:"reply,omitempty"`
	// Answer is set for what a check of one of Kami's answers found. It goes to Chat, where
	// that answer is, and the background Agent has no part in it.
	Answer *CheckedAnswer `json:"answer,omitempty"`
	// Attempt counts the turns that ended without an answer where the message goes now.
	Attempt int   `json:"attempt,omitempty"`
	Tries   int   `json:"tries,omitempty"`
	RetryAt int64 `json:"retryAt,omitempty"`
}

// CheckedAnswer is the answer that a message corrects or adds to.
type CheckedAnswer struct {
	MessageID string `json:"messageId"` // as clients name it
	// EndSeq is where the turn of the answer ended.
	EndSeq uint64 `json:"endSeq"`
	Kind   string `json:"kind"` // correction or addition
	// Costly is worth telling also after the owner has gone on to something else.
	Costly bool `json:"costly,omitempty"`
	// Text is the start of the answer, so that the chat knows which one is meant.
	Text string `json:"text"`
}

// RelayID is the ID under which the present attempt enters a chat.
func (m OwnerMessage) RelayID() string {
	if m.Attempt == 0 {
		return m.ID
	}
	return uuid.NewSHA1(uuid.NameSpaceOID, fmt.Appendf(nil, "%s/%d", m.ID, m.Attempt)).String()
}

// Delivery is how far one step has brought a message.
type Delivery int

const (
	// DeliveryWaits is for a turn of its chat; Delivered is called when it ends. A RetryAt
	// that the step sets is another time to look again.
	DeliveryWaits Delivery = iota
	DeliveryMoved          // it can go on at once
	DeliveryDone
)

const (
	maxOwnerMessage = 8000
	// SentKept is how many of its last messages the background Agent is reminded of.
	SentKept = 30
)

// MessageOwner takes a message for the owner. It is safe when the error is nil. News that
// came in while the Agent worked is returned instead: it has to look at that first.
func (s *Service) MessageOwner(ctx context.Context, m OwnerMessage) (news string, err error) {
	if strings.TrimSpace(m.Text) == "" || len([]rune(m.Text)) > maxOwnerMessage {
		return "", errors.New("text must contain 1–8000 characters")
	}
	s.mu.Lock()
	state, enabled := s.snapshotLocked(), s.enabled
	s.mu.Unlock()
	if !enabled || state.MainSessionID == "" || s.hooks.Deliver == nil {
		return "", errors.New("messages to the user are unavailable while background work is off")
	}
	if slices.Contains(state.Sent, m.ID) || slices.ContainsFunc(state.Messages, func(each OwnerMessage) bool { return each.ID == m.ID }) {
		return "", nil // The same call again.
	}
	if s.hooks.PrepareMessage != nil && m.Answer == nil {
		if news, err = s.hooks.PrepareMessage(ctx, &m); err != nil || news != "" {
			return news, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.snapshotLocked()
	next.Messages = append(next.Messages, m)
	if m.Answer == nil {
		next.Sent = append(next.Sent, m.ID)
		next.Sent = next.Sent[max(0, len(next.Sent)-SentKept):]
	}
	if err := s.saveLocked(next); err != nil {
		return "", err
	}
	s.Delivered()
	return "", nil
}

// Delivered has the messages looked at again: a turn that answers one has ended, or
// background work was switched on.
func (s *Service) Delivered() {
	if s.hooks.Deliver == nil {
		return // Nothing would release the clock.
	}
	release := clock.Hold()
	select {
	case s.messages <- release:
	default:
		release()
	}
}

// deliverMessages brings every message where it belongs until the context ends. It works
// beside the runs, since a turn of a chat can take as long as one.
func (s *Service) deliverMessages(ctx context.Context) {
	timer, release := clock.NewTimer(0), clock.Hold()
	defer func() {
		timer.Stop()
		release()
		select {
		case release := <-s.messages:
			release()
		default:
		}
	}()
	for {
		if again := s.deliverOnce(ctx); again.IsZero() {
			timer.Stop()
		} else {
			timer.Reset(max(0, again.Sub(s.now())))
		}
		release()
		select {
		case <-ctx.Done():
			return
		case release = <-s.messages:
		case <-timer.C:
			release = func() {}
		}
	}
}

// deliverOnce takes each message as far as it goes now, and gives the time to try again.
// While background work is off, also before the settings are known, the messages wait;
// Configure has them looked at again.
func (s *Service) deliverOnce(ctx context.Context) (again time.Time) {
	state := s.Snapshot()
	later := func(at time.Time) {
		if again.IsZero() || at.Before(again) {
			again = at
		}
	}
	for _, m := range state.Messages {
		for ctx.Err() == nil {
			if !s.isEnabled() {
				return time.Time{}
			}
			if at := time.UnixMilli(m.RetryAt); at.After(s.now()) {
				later(at)
				break
			}
			next, how, err := s.hooks.Deliver(ctx, state, m)
			if ctx.Err() != nil {
				return time.Time{}
			}
			if err == nil && how == DeliveryWaits {
				if at := time.UnixMilli(next.RetryAt); at.After(s.now()) {
					later(at) // The chat should rest a little longer.
				}
				break
			}
			if err != nil {
				slog.Warn("bring a message to the owner", "message", m.ID, "error", err)
				next.RetryAt = s.now().Add(min(time.Hour, time.Minute<<min(next.Tries, 6))).UnixMilli()
				next.Tries++
			} else {
				next.Tries, next.RetryAt = 0, 0
			}
			if err := s.keepMessage(next, how == DeliveryDone); err != nil {
				slog.Error("save a message to the owner", "message", m.ID, "error", err)
				later(s.now().Add(saveRetry)) // What was delivered already is not repeated.
				break
			}
			if err != nil {
				later(time.UnixMilli(next.RetryAt))
				break
			}
			if how == DeliveryDone {
				break
			}
			m = next
		}
	}
	return again
}

// Waiting tells whether a message is still on its way to the owner.
func (s *Service) Waiting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.state.Messages) > 0
}

// Enabled tells whether background work is on and knows the main chat.
func (s *Service) Enabled() bool { return s.isEnabled() && s.Snapshot().MainSessionID != "" }

func (s *Service) isEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled
}

func (s *Service) keepMessage(m OwnerMessage, done bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.snapshotLocked()
	i := slices.IndexFunc(next.Messages, func(each OwnerMessage) bool { return each.ID == m.ID })
	if i < 0 {
		return nil
	}
	if done {
		next.Messages = slices.Delete(next.Messages, i, i+1)
	} else {
		next.Messages[i] = m
	}
	return s.saveLocked(next)
}

// NewsSince gives the events that wait for a run of their own and that match.
func (s *Service) NewsSince(match func(PluginEvent) bool) []PluginEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.pendingEvents), func(e PluginEvent) bool { return !match(e) })
}
