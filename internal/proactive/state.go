package proactive

import (
	"time"
)

const (
	StabilityWindow = 10 * time.Minute
	MinimumInterval = 30 * time.Minute
)

type WakeReason string

const (
	InitialWake  WakeReason = "initial"
	ProgressWake WakeReason = "scheduled-progress"
	ChangeWake   WakeReason = "information-changed"
	RecoverWake  WakeReason = "recovery"
	EnabledWake  WakeReason = "enabled"
	PluginWake   WakeReason = "plugin-event"
	RequestWake  WakeReason = "user-request"
	TaskWake     WakeReason = "task-news"
	UpkeepWake   WakeReason = "memory-upkeep"
)

// State persists wake arrangements and delivery receipts, not a second copy of conversations.
// NextCheck and delivery-turn fields are retained only to migrate existing installations.
type State struct {
	SchemaVersion    int          `json:"schemaVersion,omitempty"`
	Progress         []Progress   `json:"progress,omitempty"`
	ActiveProgress   []Progress   `json:"activeProgress,omitempty"`
	SessionID        string       `json:"sessionId"`
	MainSessionID    string       `json:"mainSessionId"`
	NextCheck        *LegacyCheck `json:"nextCheck,omitempty"`
	LastRunStartedAt int64        `json:"lastRunStartedAt,omitempty"`
	LastCompletedAt  int64        `json:"lastCompletedAt,omitempty"`
	RunPending       bool         `json:"runPending,omitempty"` // timestamps can be equal across immediate turns
	PendingChange    bool         `json:"pendingChange"`
	LastChangeAt     int64        `json:"lastChangeAt,omitempty"`
	LastError        string       `json:"lastError,omitempty"`
	// CompletedTurn identifies the latest completed turn. The JSON key retains
	// its original spelling so existing state files resume without conversion.
	CompletedTurn uint64 `json:"resultTurn,omitempty"`
	// A durable notification uses this same message ID when retried. Its body
	// remains in the background journal, not in a second change-content queue.
	DeliveryMessageID string `json:"deliveryMessageId,omitempty"`
	DeliveryTurn      uint64 `json:"deliveryTurn,omitempty"`
	// UpkeepAt is when the notes were last looked through for upkeep, with or without a run.
	UpkeepAt int64 `json:"upkeepAt,omitempty"`
	// News of tasks that the Agent started waits here until its next run has it.
	News []Message `json:"news,omitempty"`
	// Messages are on their way to the owner. Sent names the last ones that were taken.
	Messages []OwnerMessage `json:"messages,omitempty"`
	Sent     []string       `json:"sent,omitempty"`
}

// upkeepHour is when the owner's day is over, so that what ended with it is past.
const upkeepHour = 4

// NextUpkeep is the first such hour after the last upkeep. A Host that was off then
// makes up for it once.
func (s State) NextUpkeep(zone *time.Location) time.Time {
	last := time.UnixMilli(s.UpkeepAt).In(zone)
	at := time.Date(last.Year(), last.Month(), last.Day(), upkeepHour, 0, 0, 0, zone)
	if !at.After(last) {
		at = time.Date(last.Year(), last.Month(), last.Day()+1, upkeepHour, 0, 0, 0, zone)
	}
	return at
}

func (s *State) Changed(now time.Time) {
	s.PendingChange = true
	s.LastChangeAt = now.UnixMilli()
}

// ChangeWakeAt applies only to the information-change trigger. A timed
// check, initialization or recovery does not pass through this gate.
func (s State) ChangeWakeAt() time.Time {
	if !s.PendingChange {
		return time.Time{}
	}
	at := time.UnixMilli(s.LastChangeAt).Add(StabilityWindow)
	if s.LastRunStartedAt != 0 {
		minimum := time.UnixMilli(s.LastRunStartedAt).Add(MinimumInterval)
		if minimum.After(at) {
			at = minimum
		}
	}
	return at
}

func (s State) NextWake() (time.Time, WakeReason) {
	var at time.Time
	var reason WakeReason
	for _, item := range s.Progress {
		due := item.UnixMilli()
		if s.LastError != "" && due <= s.LastRunStartedAt {
			continue
		}
		candidate := time.UnixMilli(due)
		if at.IsZero() || candidate.Before(at) {
			at, reason = candidate, ProgressWake
		}
	}
	// A failed earlier change check does not cancel an AI-selected future
	// opportunity. Suppress only a timer already attempted at/after its time,
	// so a failed overdue check cannot spin on the same due timestamp.
	if s.NextCheck != nil && (at.IsZero() || s.NextCheck.UnixMilli() < at.UnixMilli()) && (s.LastError == "" || s.NextCheck.UnixMilli() > s.LastRunStartedAt) {
		at, reason = time.UnixMilli(s.NextCheck.UnixMilli()), ProgressWake
	}
	if changed := s.ChangeWakeAt(); !changed.IsZero() && (s.LastError == "" || s.LastChangeAt > s.LastRunStartedAt) && (at.IsZero() || changed.Before(at)) {
		at, reason = changed, ChangeWake
	}
	return at, reason
}
