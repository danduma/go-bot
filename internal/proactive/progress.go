package proactive

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Progress is a future opportunity to continue work in the same background Agent.
// It is not a separate task runner or a copy of the user's maintenance goals.
type Progress struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Purpose string `json:"purpose"`
}

func (p Progress) UnixMilli() int64 { t, _ := time.Parse(time.RFC3339Nano, p.At); return t.UnixMilli() }

type Message struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Task string `json:"task,omitempty"` // the task whose news it is
}

func (s *Service) saveLocked(next State) error {
	if err := s.save(next); err != nil {
		return err
	}
	s.state = next
	s.signal()
	return nil
}

// ManageProgress commits immediately; later failure or interruption of the turn does not undo it.
func (s *Service) ManageProgress(operation, id, at, purpose string) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.snapshotLocked()
	if operation == "list" {
		if next.Progress == nil {
			return []Progress{}, nil
		}
		return next.Progress, nil
	}
	index := -1
	for i, p := range next.Progress {
		if p.ID == id {
			index = i
			break
		}
	}
	switch operation {
	case "create":
		if id == "" {
			id = uuid.NewString()
		}
		if index >= 0 {
			return next.Progress[index], nil
		} // Stable tool-call identity on retry.
		if len(next.Progress) >= 256 {
			return nil, errors.New("at most 256 background progress arrangements are allowed")
		}
	case "update", "cancel":
		if index < 0 {
			if operation == "cancel" {
				return map[string]any{"id": id, "cancelled": true}, nil
			}
			return nil, errors.New("background progress arrangement not found; list current arrangements")
		}
	default:
		return nil, errors.New("unknown background progress operation")
	}
	if operation == "cancel" {
		next.Progress = append(next.Progress[:index], next.Progress[index+1:]...)
		return map[string]any{"id": id, "cancelled": true}, s.saveLocked(next)
	}
	item := Progress{ID: id, At: at, Purpose: purpose}
	if operation == "update" {
		item = next.Progress[index]
		if at != "" {
			item.At = at
		}
		if purpose != "" {
			item.Purpose = purpose
		}
	}
	instant, err := time.Parse(time.RFC3339Nano, item.At)
	if err != nil || !instant.After(s.now()) {
		return nil, errors.New("at must be a future absolute RFC3339 time with a timezone")
	}
	item.At = instant.Format(time.RFC3339Nano)
	if strings.TrimSpace(item.Purpose) == "" || len([]rune(item.Purpose)) > 4000 {
		return nil, errors.New("purpose must contain 1–4000 characters")
	}
	if operation == "create" {
		next.Progress = append(next.Progress, item)
	} else {
		next.Progress[index] = item
	}
	sort.SliceStable(next.Progress, func(i, j int) bool { return next.Progress[i].UnixMilli() < next.Progress[j].UnixMilli() })
	return item, s.saveLocked(next)
}

// SendToMain uses the main Session's existing durable inbox and idempotent
// admission. Tool errors are handled by the ordinary Agent loop.
func (s *Service) SendToMain(ctx context.Context, id, text string) (Message, error) {
	if strings.TrimSpace(text) == "" || len([]rune(text)) > 8000 {
		return Message{}, errors.New("message must contain 1–8000 characters")
	}
	s.mu.Lock()
	state := s.snapshotLocked()
	enabled := s.enabled
	s.mu.Unlock()
	if !enabled || state.MainSessionID == "" || s.hooks.DeliverMessage == nil {
		return Message{}, errors.New("background main-message delivery unavailable")
	}
	message := Message{ID: id, Text: text}
	if err := s.hooks.DeliverMessage(ctx, state, message); err != nil {
		return Message{}, err
	}
	return message, nil
}
