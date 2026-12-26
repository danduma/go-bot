package host

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"kami/harness/agent"
	"kami/harness/clock"
	"kami/harness/failure"
	"kami/harness/schedule"
	sessionformat "kami/harness/session"
	"kami/internal/connectors"
)

const (
	// ownerLull is how long after an exchange with the owner their chat counts as resting.
	// What is important waits only for the answer that is being written.
	ownerLull = 2 * time.Minute
	firstWeek = 7 * 24 * time.Hour
)

// serveMainDuties lets the main chat have duties, such as a morning message. Call it
// before the schedules start.
func (b *backgroundService) serveMainDuties() {
	b.duties.Main = func() string {
		if settings := b.settings.Load(); settings != nil {
			return settings.MainSessionID
		}
		return ""
	}
	b.duties.Rests = b.rests
	b.duties.Refresh = func(ctx context.Context) {
		if b.copies == nil {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
		defer cancel()
		if err := b.copies.Refresh(ctx); err != nil {
			slog.Warn("look for changes before a duty of the main chat", "error", err)
		}
	}
}

// rests gives the time from which something may be said in a chat unasked.
func (b *backgroundService) rests(chat string) time.Time {
	runtime, open := b.native.Session(chat)
	if !open {
		return time.Time{} // Nobody is talking there.
	}
	_, inbox, err := runtime.Conversation()
	if err != nil {
		return time.Time{} // The delivery meets the same, and tells of it.
	}
	// Only a turn is an exchange. A background job may run for days.
	if inbox.StartsTurn() || runtime.OpenTurn() != 0 {
		return clock.Now().Add(b.lull)
	}
	events, err := runtime.DurableSessionEvents()
	if err != nil {
		return time.Time{}
	}
	return exchangeEnd(events).Add(b.lull)
}

// exchangeEnd is when Kami finished the last turn that the owner had a word in, or when
// they wrote if it has no end. It is zero in a chat where they never wrote.
func exchangeEnd(events []sessionformat.Event) time.Time {
	var at int64
	talking := false
	for _, event := range events {
		if _, ok := wordsOfOwner(event); ok {
			talking, at = true, event.Time
		} else if event.Type == "turn/end" && talking {
			talking, at = false, event.Time
		}
	}
	if at == 0 {
		return time.Time{}
	}
	return time.UnixMilli(at)
}

// tips are what a new owner may not have found yet, by what shows that they have.
var tips = []struct{ feature, text string }{
	{"topics", "Topics such as Travel or Work: each is a lasting chat with its own notes, and @ brings one into any chat."},
	{"duties", "Work that you do without being asked each time, such as a short message every morning or evening."},
	{"reminders", "Reminders and tasks at set times, by just saying so in a chat."},
	{"goals", "The Goals page, where you keep the progress of what they want to reach."},
	{"connections", "Connecting mail or a calendar, which you can then read for them."},
	{"apps", "Small apps that you make for them on request, such as a budget or a packing list."},
	{"files", "Sending you a photo or a file to read."},
}

// firstWeekTips names what a new owner has not used yet. After a week, and for an owner who
// wants few messages, there is nothing to suggest.
func (b *backgroundService) firstWeekTips(ctx context.Context, main string, now time.Time) []agent.RuntimeContextSection {
	header, err := findHostSession(ctx, b.root, main)
	if err != nil || now.Sub(time.UnixMilli(header.CreatedAt)) >= firstWeek || b.pages != nil && b.pages.Snapshot().CheckIns == "fewer" {
		return nil
	}
	used, err := b.usedFeatures(ctx)
	if err != nil {
		failure.Report(ctx, err, "looking for what the owner has used")
		return nil // A tip about something they know is worse than none.
	}
	var unused []string
	for _, tip := range tips {
		if !used[tip.feature] {
			unused = append(unused, tip.text)
		}
	}
	if len(unused) == 0 {
		return nil
	}
	data, _ := json.Marshal(unused)
	return []agent.RuntimeContextSection{{Name: "proactive:first-week", Text: "The user is in their first week with you. This is what they have not used yet; they know everything else, so give no tips about that. If one of these would help with something they are doing now, you may tell them in one or two sentences with message_owner, not important and without a topic: at most one tip a day, never one that you gave before, and none once they have dismissed or turned down tips. This list replaces earlier ones: " + string(data)}}
}

// usedFeatures reads it from what was said and done in the owner's chats, and from what is
// there now. What was tried and removed again was used too.
func (b *backgroundService) usedFeatures(ctx context.Context) (map[string]bool, error) {
	used := map[string]bool{}
	if b.pages != nil && len(b.pages.Snapshot().Goals) > 0 {
		used["goals"] = true
	}
	if b.duties != nil {
		rows, err := b.duties.All(true)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			used["duties"] = used["duties"] || len(row.Duties) > 0
		}
	}
	if b.native.Schedule != nil {
		made, err := ownerMadeReminder(b.native.Schedule)
		if err != nil {
			return nil, err
		}
		used["reminders"] = made
	}
	if accounts, ok := b.copies.(interface {
		List() ([]connectors.Connection, error)
	}); ok {
		rows, err := accounts.List()
		if err != nil {
			return nil, err
		}
		used["connections"] = len(rows) > 0
	}
	for cursor := ""; ; {
		page, err := b.native.List(ctx, cursor, 100)
		if err != nil {
			return nil, err
		}
		for _, header := range page.Sessions {
			if !readableHostSession(header) {
				continue
			}
			artifact, err := b.native.SessionArtifact(ctx, header.ID)
			if err != nil {
				return nil, err
			}
			topic := ""
			if b.topics != nil {
				if topic, err = b.topics.ChatTopic(header.ID); err != nil {
					return nil, err
				}
			}
			featuresIn(artifact.Events, topic != "", used)
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			return used, nil
		}
		cursor = page.NextCursor
	}
}

// ownerMadeReminder reports whether the owner made a schedule on the Tasks page. Those that
// were asked for in a chat are found there, since Kami also makes some unasked.
func ownerMadeReminder(schedules *schedule.Service) (bool, error) {
	entries, err := schedules.Catalog()
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Duty != "" {
			continue
		}
		if len(entry.InvolvedSessionIDs) == 0 {
			return true, nil // A chat that makes one is always involved.
		}
		task, found, err := schedules.LookupFor(entry.InvolvedSessionIDs[0], entry.Record.ID)
		if err != nil {
			return false, err
		}
		if found && task.SessionID == "" { // the chat that made it
			return true, nil
		}
	}
	return false, nil
}

// featuresIn adds what one chat shows. Only turns in which the owner wrote count, since
// Kami also works there by itself.
func featuresIn(events []sessionformat.Event, inTopic bool, used map[string]bool) {
	asked := false
	for _, event := range events {
		switch event.Type {
		case "turn/end":
			asked = false
		case "user/message":
			if _, ok := wordsOfOwner(event); !ok {
				continue
			}
			asked = true
			var message struct {
				Source  struct{ Topics []string }
				Content []struct{ Type string }
			}
			_ = json.Unmarshal(event.Data, &message) // wordsOfOwner has read it.
			used["topics"] = used["topics"] || inTopic || len(message.Source.Topics) > 0
			for _, block := range message.Content {
				used["files"] = used["files"] || block.Type != "text"
			}
		case "tool/call":
			var call struct{ Name, Arguments string }
			if !asked || json.Unmarshal(event.Data, &call) != nil {
				continue
			}
			switch {
			case call.Name == "schedule_create":
				used["reminders"] = true
			case call.Name == "topics" && strings.Contains(call.Arguments, "set_duty"):
				used["duties"] = true
			case call.Name == "goals" && !strings.Contains(call.Arguments, `"list"`):
				used["goals"] = true
			case call.Name == "app" && !strings.Contains(call.Arguments, `"list"`):
				used["apps"] = true
			}
		}
	}
}
