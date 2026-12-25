package host

import (
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"kami/harness/agent"
	"kami/harness/clock"
	sessionformat "kami/harness/session"
	"kami/internal/topics"
)

// remindedDuties names the duties that the schedule messages of a turn ask for.
func remindedDuties(duties *topics.Duties, events []sessionformat.Event) []string {
	var paths []string
	for _, event := range events {
		if event.Type != "user/message" {
			continue
		}
		var message struct {
			Source  struct{ Kind, Form string }
			Content []struct{ Type, Text string }
		}
		if json.Unmarshal(event.Data, &message) != nil || message.Source.Kind != "schedule" || message.Source.Form != "" {
			continue
		}
		for _, block := range message.Content {
			paths = append(paths, duties.Reminded(block.Text)...)
		}
	}
	return paths
}

// recordDuties keeps the end of a turn as the result of the duties it was for.
func recordDuties(duties *topics.Duties, sessionID string, events []sessionformat.Event) {
	paths := remindedDuties(duties, events)
	if len(paths) == 0 {
		return
	}
	result := topics.DutyResult{Outcome: "completed", SessionID: sessionID, At: clock.Now().UTC().Format(time.RFC3339)}
	for _, event := range events {
		switch event.Type {
		case "assistant/message":
			if !visibleLearningMessage(event) {
				continue
			}
			result.Seq, result.MessageID = event.Seq, sessionformat.MessageBubble(events, event.Seq)
			var data struct {
				Message struct{ Content []struct{ Type, Text string } }
			}
			_ = json.Unmarshal(event.Data, &data)
			var parts []string
			for _, block := range data.Message.Content {
				if block.Type == "text" {
					parts = append(parts, block.Text)
				}
			}
			result.Text = strings.TrimSpace(sessionformat.SplitReply(strings.Join(parts, "\n")).Text)
		case "turn/end":
			var end struct {
				Reason struct {
					Kind    string
					Error   struct{ Message string }
					Failure struct{ Message string }
				}
			}
			if json.Unmarshal(event.Data, &end) == nil && end.Reason.Kind != "completed" {
				result.Outcome, result.Error = "failed", end.Reason.Error.Message+end.Reason.Failure.Message
				if result.Error == "" {
					result.Error = end.Reason.Kind
				}
			}
		}
	}
	for _, path := range paths {
		if err := duties.Record(path, result); err != nil {
			slog.Error("record the result of a duty", "duty", path, "error", err)
		}
	}
}

// newsDuties tells the background Agent what the owner wants done when something comes in,
// and gives the duties that it told of.
func newsDuties(duties *topics.Duties) (agent.RuntimeContextSection, []topics.Duty) {
	section := agent.RuntimeContextSection{Name: "proactive:duties"}
	rows, err := duties.News()
	if err != nil {
		slog.Error("read the duties for background work", "error", err)
		section.Text = "The owner's standing duties could not be read in this run."
		return section, nil
	}
	data, _ := json.Marshal(rows)
	section.Text = "Standing duties that the owner set up in their topics, to be done when news fits them. This list replaces earlier ones. For each new mail, event or other item in this run, decide whether it fits a duty; if so do what its instructions say, now, and tell the user what came of it. Do nothing for a duty that nothing fits. Whatever its instructions say needs approval must not be done without it. lastResult is what came of it before: " + string(data)
	return section, rows
}
