package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"kami/internal/durablefs"
	"kami/internal/localstate"
)

// Outcome is owner interaction with a Kami-initiated message. An empty outcome
// means the message has not yet had an interaction or reached the two-day mark.
type Outcome string

const (
	Answered  Outcome = "answered"
	Opened    Outcome = "opened"
	Dismissed Outcome = "dismissed"
	Ignored   Outcome = "ignored"
)

type LearningSource struct {
	SessionID string `json:"sessionId"`
	Seq       uint64 `json:"seq"`
}

// LearningMessage contains Host-owned delivery metadata, never message prose.
// A topic detail and its main-chat relay share MessageID and have two Sources.
type LearningMessage struct {
	MessageID string           `json:"messageId"`
	Kind      string           `json:"kind"`
	Topic     string           `json:"topic,omitempty"`
	SentAt    time.Time        `json:"sentAt"`
	Sources   []LearningSource `json:"sources"`
}

// MessageOutcome identifies a message by its delivery ID or a committed source.
// A reply or reaction is Answered. Only Host event handlers call this API after
// their existing account authorization; it is not an agent tool.
type MessageOutcome struct {
	MessageID string    `json:"messageId,omitempty"`
	SessionID string    `json:"sessionId,omitempty"`
	Seq       uint64    `json:"seq,omitempty"`
	Outcome   Outcome   `json:"outcome"`
	At        time.Time `json:"at"`
}

type LearningObservation struct {
	Outcome Outcome   `json:"outcome"`
	At      time.Time `json:"at"`
}

type LearningRecord struct {
	LearningMessage
	Observations []LearningObservation `json:"observations,omitempty"`
	Outcome      Outcome               `json:"outcome,omitempty"`
	At           time.Time             `json:"at,omitempty"`
}

// LearningStore is one per account, shared by delivery and owner event handlers.
// Notes remain the only learned-rule store. This file records evidence, not
// preferences or a second personality. Load per operation so restart retains it.
type LearningStore struct {
	Path string
	mu   sync.Mutex
}

func (s *LearningStore) load() ([]LearningRecord, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []LearningRecord
	err = json.Unmarshal(data, &rows)
	return rows, err
}

func (s *LearningStore) save(rows []LearningRecord) error {
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	if err := durablefs.EnsureDirectory(filepath.Dir(s.Path)); err != nil {
		return err
	}
	return localstate.WritePrivate(s.Path, data)
}

func (s *LearningStore) RecordMessage(ctx context.Context, message LearningMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if message.MessageID == "" || message.Kind == "" || message.SentAt.IsZero() || len(message.Sources) == 0 {
		return errors.New("learning message requires delivery identity, kind, time and journal source")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.load()
	if err != nil {
		return err
	}
	for i := range rows {
		if rows[i].MessageID != message.MessageID {
			continue
		}
		changed := false
		if message.SentAt.Before(rows[i].SentAt) {
			rows[i].SentAt, changed = message.SentAt, true
		}
		if rows[i].Topic == "" && message.Topic != "" {
			rows[i].Topic, changed = message.Topic, true
		}
		for _, source := range message.Sources {
			if !slices.Contains(rows[i].Sources, source) {
				rows[i].Sources = append(rows[i].Sources, source)
				changed = true
			}
		}
		if !changed {
			return nil
		}
		return s.save(rows)
	}
	return s.save(append(rows, LearningRecord{LearningMessage: message}))
}

func matchesLearningMessage(row LearningRecord, event MessageOutcome) bool {
	if event.MessageID != "" {
		return row.MessageID == event.MessageID
	}
	return event.SessionID != "" && slices.Contains(row.Sources, LearningSource{SessionID: event.SessionID, Seq: event.Seq})
}

func addLearningObservation(row *LearningRecord, event MessageOutcome) bool {
	observation := LearningObservation{Outcome: event.Outcome, At: event.At}
	for _, previous := range row.Observations {
		if previous.Outcome == observation.Outcome && previous.At.Equal(observation.At) {
			return false
		}
	}
	row.Observations = append(row.Observations, observation)
	return true
}

func (s *LearningStore) RecordOutcome(ctx context.Context, event MessageOutcome) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if event.At.IsZero() || (event.Outcome != Answered && event.Outcome != Opened && event.Outcome != Dismissed) {
		return errors.New("learning outcome requires an observed owner interaction and time")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.load()
	if err != nil {
		return err
	}
	for i := range rows {
		if matchesLearningMessage(rows[i], event) {
			if !addLearningObservation(&rows[i], event) {
				return nil
			}
			return s.save(rows)
		}
	}
	// Owner replies to ordinary requested answers and Feed ratings are not
	// evidence about Kami-initiated messages.
	return nil
}

// RecordReply associates an unquoted owner reply with the latest preceding
// Kami-initiated message in that conversation. Explicit reply/reaction targets
// instead use RecordOutcome with their exact journal source.
func (s *LearningStore) RecordReply(ctx context.Context, sessionID string, seq uint64, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.load()
	if err != nil {
		return err
	}
	selected, latest := -1, uint64(0)
	for i, row := range rows {
		for _, source := range row.Sources {
			if source.SessionID == sessionID && source.Seq < seq && source.Seq > latest {
				selected, latest = i, source.Seq
			}
		}
	}
	if selected < 0 || !addLearningObservation(&rows[selected], MessageOutcome{Outcome: Answered, At: at}) {
		return nil
	}
	return s.save(rows)
}

// List computes ignored from the supplied harness clock sample. Its time is the
// actual two-day deadline, not the time a background run happened to notice it.
// Positive interaction prevents ignored; answers supersede earlier dismissals.
func (s *LearningStore) List(ctx context.Context, now time.Time) ([]LearningRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.load()
	if err != nil {
		return nil, err
	}
	rank := map[Outcome]int{Opened: 1, Dismissed: 2, Answered: 3}
	for i := range rows {
		row := &rows[i]
		for _, observation := range row.Observations {
			if observation.At.After(now) {
				continue
			}
			if rank[observation.Outcome] > rank[row.Outcome] || (observation.Outcome == row.Outcome && observation.At.Before(row.At)) {
				row.Outcome, row.At = observation.Outcome, observation.At
			}
		}
		deadline := row.SentAt.Add(48 * time.Hour)
		if row.Outcome == "" && !now.Before(deadline) {
			row.Outcome, row.At = Ignored, deadline
		}
	}
	return rows, nil
}
