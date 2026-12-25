package driver

import (
	"encoding/json"
	"fmt"
	"strings"
)

type acpUpdate struct {
	Kind      string `json:"sessionUpdate"`
	MessageID string
	Content   json.RawMessage // one part of a message, or a list of them for a tool
	ToolID    string          `json:"toolCallId"`
	Name      string          // agy's own; the protocol has only the kind
	ToolKind  string          `json:"kind"`
	Title     string
	Status    string
	Used      int64
	RawInput  json.RawMessage
	RawOutput json.RawMessage
}

// failed tells whether a command that a tool ran did. The code is agy's own.
func (u acpUpdate) failed() bool {
	var output struct {
		ExitCode int `json:"exit_code"`
	}
	_ = json.Unmarshal(u.RawOutput, &output)
	return u.Status == "failed" || output.ExitCode != 0
}

func (u acpUpdate) text() string {
	var part struct{ Text string }
	_ = json.Unmarshal(u.Content, &part)
	return part.Text
}

// output returns what a tool answered.
func (u acpUpdate) output() string {
	var parts []struct{ Content struct{ Text string } }
	_ = json.Unmarshal(u.Content, &parts)
	var texts []string
	for _, part := range parts {
		if part.Content.Text != "" {
			texts = append(texts, part.Content.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// acpReplay collects what a session/load tells of the past. It says where messages
// begin, but not which of them joined a running turn, so each has a turn of its own here.
type acpReplay struct {
	session string
	turns   []Turn
	message string
}

func (r *acpReplay) add(u acpUpdate) {
	if u.Kind == "user_message_chunk" {
		r.turns = append(r.turns, Turn{ID: fmt.Sprintf("%s#%d", r.session, len(r.turns)+1), Messages: []HistoryMessage{{Text: u.text()}}})
		r.message = ""
		return
	}
	if len(r.turns) == 0 {
		return
	}
	turn := &r.turns[len(r.turns)-1]
	switch u.Kind {
	case "tool_call":
		turn.Outcome = "" // It ended in the middle, unless an answer follows.
	case "agent_message_chunk":
		text := u.text()
		if _, bad := complaintIn(text); bad {
			turn.Outcome = Failed
			return
		}
		if r.message == u.MessageID && r.message != "" {
			text = turn.Final + text
		}
		turn.Final, turn.Outcome, r.message = text, Completed, u.MessageID
	}
}

// complaintIn finds an error of the model. agy writes it as a message and then ends the
// turn as if all were well.
func complaintIn(text string) (string, bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(text), "⚠ agent executor error:")
	return strings.TrimSpace(rest), found
}

func complaintCode(text string) string {
	has := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(text, word) {
				return true
			}
		}
		return false
	}
	switch {
	case has("RESOURCE_EXHAUSTED"):
		return QuotaUsedUp
	case has("Error 429"):
		return RateLimited
	case has("UNAUTHENTICATED", "PERMISSION_DENIED", "Error 401", "Error 403"):
		return SignInNeeded
	case has("NOT_FOUND", "Error 404"):
		return ModelUnavailable
	case has("UNAVAILABLE", "INTERNAL", "Error 5"):
		return Unavailable
	case has("connection refused", "no such host", "network is unreachable", "i/o timeout"):
		return NetworkDown
	}
	return ExecutionFailed
}

func (a *acp) notified(method string, params json.RawMessage) {
	var line struct {
		SessionID string
		Update    acpUpdate
	}
	if method != "session/update" || !a.take(params, &line) {
		return
	}
	u := line.Update
	a.refused = false
	if a.loading != nil {
		a.loading.add(u)
		return
	}
	if line.SessionID != a.id {
		return
	}
	switch u.Kind {
	case "agent_message_chunk", "agent_thought_chunk", "tool_call", "plan":
		// The first sign of work proves the message that opened the turn.
		if a.turn == nil && len(a.prompts) > 0 {
			a.accept(a.prompts[0])
		}
	}
	if a.turn == nil {
		return
	}
	tell, turn := a.session.tell, a.turn.id
	switch u.Kind {
	case "agent_message_chunk":
		text := u.text()
		if complaint, bad := complaintIn(text); bad {
			a.said()
			a.complaint = complaint
			return
		}
		if text == "" {
			return
		}
		if a.complaint != "" {
			tell(Event{Kind: Notice, TurnID: turn, Text: a.complaint, Failure: newFailure(complaintCode(a.complaint), a.complaint)})
			a.complaint = ""
		}
		if a.writing.id != u.MessageID {
			a.said()
		}
		a.writing.id = u.MessageID
		a.writing.text += text
		tell(Event{Kind: Text, TurnID: turn, MessageID: u.MessageID, Text: text})
	case "agent_thought_chunk":
		if text := u.text(); text != "" {
			tell(Event{Kind: Reasoning, TurnID: turn, MessageID: u.MessageID, Text: text})
		}
	case "tool_call", "tool_call_update":
		if u.Kind == "tool_call" {
			a.said()
			a.startTool(u.ToolID, rpcTool{label: firstOf(u.Name, u.ToolKind), text: u.Title, more: u.RawInput})
		}
		switch u.Status {
		case "completed", "failed":
			outcome := Completed
			if u.failed() {
				outcome = Failed
			}
			a.endTool(u.ToolID, u.output(), outcome, u.RawInput, u.RawOutput)
		}
	case "usage_update": // comes when an answer of the model is complete
		a.said()
		a.turn.context = u.Used
	}
}

// said reports the message that was being written as a whole.
func (a *acp) said() {
	if a.writing.text != "" && a.turn != nil {
		a.session.tell(Event{Kind: Said, TurnID: a.turn.id, MessageID: a.writing.id, Text: a.writing.text})
		a.record[len(a.record)-1].Final = a.writing.text
	}
	a.writing.id, a.writing.text = "", ""
}
