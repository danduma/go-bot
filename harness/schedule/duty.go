package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrDuty reports a direct change of a schedule that follows a duty's note.
var ErrDuty = errors.New("schedule_belongs_to_duty")

// TopicResolver returns the chat of an active topic.
type TopicResolver func(ctx context.Context, slug string) (sessionID string, err error)

// DutyHooks connect the schedules of duties to their notes, which are the truth.
type DutyHooks struct {
	// Before brings the schedules in line with the notes. It runs before anything is
	// delivered, so a note paused in an editor is obeyed also when nobody read it since.
	Before func(context.Context)
	// Edit makes a change of the owner on the Tasks page in the note.
	Edit func(ctx context.Context, path string, request EditRequest) error
	// Rests gives the time from which a duty may write in this chat, so that it does not
	// come in the middle of an exchange. A time that has passed lets it begin.
	Rests func(sessionID string) time.Time
}

// MainDuties is the folder with the notes of the main chat's duties.
const MainDuties = "me/duties/"

// ForMainChat reports whether a schedule message asks for a duty of the main chat.
func ForMainChat(text string) bool {
	return Delivered(text) != nil && strings.Contains(text, `"`+MainDuties)
}

// waitsUntil is the time until which a due duty holds back. It runs with mu held.
func (s *Service) waitsUntil(task Task) time.Time {
	if task.Duty == "" || s.duties.Rests == nil {
		return time.Time{}
	}
	return s.duties.Rests(task.deliverySession())
}

// instructionFor says how to do a duty in the chat it runs in.
func instructionFor(duty string) string {
	if strings.HasPrefix(duty, MainDuties) {
		return dutyInstruction + mainInstruction
	}
	return dutyInstruction
}

// SetTopics is called by the Host before Start.
func (s *Service) SetTopics(resolve TopicResolver, hooks DutyHooks) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolveTopic, s.duties = resolve, hooks
}

func (s *Service) syncDuties(ctx context.Context) {
	s.mu.Lock()
	before := s.duties.Before
	s.mu.Unlock()
	if before != nil {
		before(ctx)
	}
}

func (s *Service) topicTarget(ctx context.Context, slug string) (*Target, error) {
	s.mu.Lock()
	resolve := s.resolveTopic
	s.mu.Unlock()
	if resolve == nil {
		return nil, errors.Join(ErrInvalid, errors.New("topics are not available here"))
	}
	id, err := resolve(ctx, slug)
	if err != nil {
		return nil, errors.Join(ErrInvalid, err)
	}
	return &Target{Kind: "session", SessionID: id}, nil
}

// editDutyTask takes over a change of a duty's schedule.
func (s *Service) editDutyTask(ctx context.Context, actor string, request EditRequest) (entry Entry, handled bool, err error) {
	s.mu.Lock()
	task, edit := s.tasks[request.ID], s.duties.Edit
	usable := s.started && !s.closed && !s.poisoned
	s.mu.Unlock()
	if task.Duty == "" || !usable {
		return Entry{}, false, nil
	}
	if actor != "" || edit == nil {
		return Entry{}, true, fmt.Errorf("%w: %s", ErrDuty, task.Duty)
	}
	if request.ExpectedUpdatedAt != nil {
		var expected string
		if err := json.Unmarshal(request.ExpectedUpdatedAt, &expected); err != nil {
			return Entry{}, true, ErrInvalid
		}
		if expected != task.UpdatedAt {
			return Entry{}, true, ErrConflict
		}
	}
	remove := request.Action == "delete" && request.Patch == nil
	patch := request.Patch
	if !remove && (request.Action != "update" || patch == nil || *patch == (Patch{}) || patch.Target != nil || patch.Topic != nil) {
		return Entry{}, true, errors.Join(ErrInvalid, errors.New("a duty runs in the chat of its topic"))
	}
	if err := edit(ctx, task.Duty, request); err != nil || remove {
		return Entry{}, true, err
	}
	entry, err = s.ViewTask(request.ID)
	return entry, true, err
}

// DutyTask is the schedule that a duty's note asks for.
type DutyTask struct {
	ID, Title, Prompt, RRule string
	Path, Topic, SessionID   string
	Active                   bool
}

// PutDuty makes the schedule of a duty as its note says. It changes nothing if it is
// so already, and then an occurrence that was missed is still delivered.
func (s *Service) PutDuty(ctx context.Context, duty DutyTask) (Entry, error) {
	timing := Timing{Kind: "rrule", RRule: &duty.RRule}
	target := Target{Kind: "session", SessionID: duty.SessionID}
	title := strings.TrimSpace(duty.Title)
	if letters := []rune(title); len(letters) > 120 {
		title = strings.TrimSpace(string(letters[:120]))
	}
	s.mu.Lock()
	task, exists := s.tasks[duty.ID]
	s.mu.Unlock()
	if !exists {
		task, err := s.create(ctx, duty.SessionID, &target, func(now time.Time) (Record, error) {
			record, err := timing.build(duty.ID, title, duty.Prompt, now)
			if err != nil {
				return Record{}, errors.Join(ErrInvalid, err)
			}
			return record, nil
		}, true, func(task *Task) {
			task.Duty, task.Topic = duty.Path, duty.Topic
			if !duty.Active {
				task.Status = "paused"
			}
		})
		if err != nil {
			return Entry{}, err
		}
		return s.ViewTask(task.Record.ID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.closed || s.poisoned {
		return Entry{}, ErrUnavailable
	}
	if task, exists = s.tasks[duty.ID]; !exists {
		return Entry{}, ErrNotFound
	}
	same, err := timing.equivalent(task.Record)
	if err != nil {
		return Entry{}, errors.Join(ErrInvalid, err)
	}
	patch := Patch{Title: &title, Prompt: &duty.Prompt, Timing: &timing}
	action := ""
	switch {
	case duty.Active && task.Status == "paused":
		action, patch.Active = "resume", &duty.Active
	case !duty.Active && (task.Status == "active" || !same):
		action = "pause"
	}
	if same && action == "" && task.Record.Title == title && task.Record.Prompt == strings.TrimSpace(duty.Prompt) &&
		task.deliverySession() == duty.SessionID && task.Duty == duty.Path && task.Topic == duty.Topic {
		return s.entryLocked(task), nil
	}
	task.Duty, task.Topic = duty.Path, duty.Topic
	updated, err := s.editLocked(ctx, task, duty.SessionID, action, &target, func(previous Record, now time.Time) (Record, error) {
		record, err := applyTimingPatch(previous, patch, now)
		if err != nil {
			return Record{}, errors.Join(ErrInvalid, err)
		}
		return record, nil
	}, true)
	if err != nil {
		return Entry{}, err
	}
	return s.entryLocked(updated), nil
}

// StopDuty pauses a duty whose note cannot be followed, or removes one whose note is
// gone. Its schedule may be gone already.
func (s *Service) StopDuty(ctx context.Context, id string, remove bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.closed || s.poisoned {
		return ErrUnavailable
	}
	task, exists := s.tasks[id]
	if !exists || task.Duty == "" {
		return nil
	}
	if remove {
		if err := s.mutateLocked(ctx, id, nil, true); err != nil {
			return err
		}
		delete(s.executing, id)
		return nil
	}
	if task.Status != "active" {
		return nil
	}
	_, err := s.editLocked(ctx, task, task.deliverySession(), "pause", nil, func(record Record, _ time.Time) (Record, error) { return record, nil }, true)
	return err
}

// RRuleText writes a time in the form that a duty's note keeps.
func (t Timing) RRuleText(now time.Time) (string, error) {
	record, err := t.build("duty", "Duty", "Duty", now)
	if err != nil {
		return "", errors.Join(ErrInvalid, err)
	}
	const wall = "20060102T150405"
	local := func(rule string) (string, error) {
		clock, _, err := parseClock(record.Time)
		if err != nil {
			return "", err
		}
		zone, name, err := parseZone(record.TimeZone)
		if err != nil {
			return "", err
		}
		start := fmt.Sprintf("%sT%02d%02d%02d", now.In(zone).Format("20060102"), clock.hour, clock.minute, clock.second)
		return "DTSTART;TZID=" + name + ":" + start + "\nRRULE:" + rule, nil
	}
	switch record.Kind {
	case "rrule":
		return record.RRule, nil
	case "at", "after":
		at, err := time.Parse(time.RFC3339Nano, record.ScheduledAt)
		return "DTSTART:" + at.UTC().Format(wall) + "Z\nRRULE:FREQ=DAILY;COUNT=1", err
	case "daily":
		return local("FREQ=DAILY")
	case "weekly":
		days := make([]string, 0, len(record.Weekdays))
		for _, day := range record.Weekdays {
			days = append(days, []string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"}[day-1])
		}
		return local("FREQ=WEEKLY;BYDAY=" + strings.Join(days, ","))
	case "every":
		for _, unit := range []struct {
			name    string
			seconds int64
		}{{"DAILY", 86400}, {"HOURLY", 3600}, {"MINUTELY", 60}} {
			if record.EverySeconds%unit.seconds == 0 {
				return fmt.Sprintf("DTSTART:%sZ\nRRULE:FREQ=%s;INTERVAL=%d", now.UTC().Format(wall), unit.name, record.EverySeconds/unit.seconds), nil
			}
		}
	}
	return "", errors.Join(ErrInvalid, errors.New("a duty cannot keep this kind of time; give an RRULE"))
}

const (
	singleReminder  = "[SCHEDULE REMINDER]\n"
	reminderBatch   = "[SCHEDULE REMINDER BATCH]\n"
	reminderID      = "schedule_id_json: "
	reminderList    = "reminders_json: "
	dutyInstruction = "\nWhat has a duty_note is a standing duty of this chat, which the owner set up. Do it now; your reply is its result, so say what came of it. Ask before anything that the duty says needs approval. A change that has to wait for the owner's button is asked for by its tool."
	mainInstruction = " It is a message that the user did not ask for just now. So follow their preferences, also those of the topic that a thing belongs to: leave out what they no longer want to hear of, what they have dealt with, and what you have told them here already. Look at the present state before you call something open. If their preferences rule this message out, or nothing that the duty asks for is left, finish without writing anything."
)

// Delivered names the tasks whose reminder a schedule message holds.
func Delivered(text string) []string {
	var ids []string
	batch := strings.HasPrefix(text, reminderBatch)
	if !batch && !strings.HasPrefix(text, singleReminder) {
		return nil
	}
	for line := range strings.SplitSeq(text, "\n") {
		if raw, ok := strings.CutPrefix(line, reminderID); ok && !batch {
			var id string
			if json.Unmarshal([]byte(raw), &id) == nil {
				ids = append(ids, id)
			}
		} else if raw, ok := strings.CutPrefix(line, reminderList); ok && batch {
			var items []reminder
			if json.Unmarshal([]byte(raw), &items) == nil {
				for _, item := range items {
					ids = append(ids, item.ScheduleID)
				}
			}
		}
	}
	return slices.Compact(ids)
}

type reminder struct {
	ScheduleID     string `json:"schedule_id"`
	OccurrenceAt   string `json:"occurrence_at"`
	ReminderPrompt string `json:"reminder_prompt"`
	DutyNote       string `json:"duty_note,omitempty"`
}
