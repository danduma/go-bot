package driver

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"kami/enginebridge"
)

// claudeLine holds what Kami needs of the lines that Claude writes. A later version can
// add kinds of lines and fields; those are passed over.
type claudeLine struct {
	Type, Subtype string
	UUID          string
	Session       string   `json:"session_id"`
	Helper        *string  `json:"parent_tool_use_id"` // the call that started the helper it comes from
	Opener        string   `json:"user_message_uuid"`
	Messages      []string `json:"user_message_uuids"` // what the turn answers
	Message       struct {
		ID      string
		Content json.RawMessage
		Usage   *claudeUsage
	}
	Replay bool `json:"isReplay"`

	// Of the answer to a request, or of a request.
	Response struct {
		Subtype   string
		RequestID string `json:"request_id"`
		Error     string
		Response  json.RawMessage
	}
	RequestID string `json:"request_id"`

	// Of command_lifecycle, which follows a message on its way.
	Command string `json:"command_uuid"`
	State   string

	// Of an event of the model's stream.
	Event struct {
		Type    string
		Message struct{ ID string }
		Delta   struct{ Type, Text, Thinking string }
	}
	StreamID string `json:"api_message_id"`

	// Of the system.
	Status      string
	Tasks       []struct{ Description string }
	Servers     []struct{ Name, Status string } `json:"mcp_servers"`
	Attempt     int
	MaxRetries  int `json:"max_retries"`
	ErrorStatus int `json:"error_status"`
	Content     string

	Limits claudeLimits `json:"rate_limit_info"`

	// Of a result, and of a message that Claude Code writes in place of the model.
	IsError        bool   `json:"is_error"`
	Error          string // such as authentication_failed
	Errors         []string
	Result         string
	Usage          *claudeUsage
	TerminalReason string `json:"terminal_reason"`
	APIError       string `json:"api_error"`
	APIErrorType   string `json:"api_error_type"`
	APIErrorStatus int    `json:"api_error_status"`
	Synthetic      bool   `json:"is_api_error_message"`
}

type claudeBlock struct {
	Type, Text string
	ID, Name   string
	Input      json.RawMessage
	Call       string `json:"tool_use_id"`
	Content    json.RawMessage
	IsError    bool `json:"is_error"`
}

type claudeUsage struct {
	Input   int64 `json:"input_tokens"`
	Written int64 `json:"cache_creation_input_tokens"`
	Cached  int64 `json:"cache_read_input_tokens"`
	Output  int64 `json:"output_tokens"`
}

type claudeLimits struct {
	Status       string
	Kind         string `json:"rateLimitType"`
	ResetsAt     int64
	Utilization  *float64
	UsingOverage bool `json:"isUsingOverage"`
	Windows      map[string]struct {
		Utilization float64
		ResetsAt    int64
	} `json:"unifiedWindows"`
}

// hear deals with one line.
func (p *claudeProcess) hear(data []byte) {
	var line claudeLine
	err := json.Unmarshal(data, &line)
	s := p.session
	p.seek(line)
	s.mu.Lock()
	defer s.mu.Unlock()
	p.heard = time.Now()
	if err != nil && (line.Type == "" || slices.Contains([]string{"assistant", "user", "result", "control_response"}, line.Type)) {
		p.unreadable = s.secrets.shortened(string(data))
	}
	switch line.Type {
	case "control_response":
		p.answered(line)
	case "control_request":
		// Nobody is there to decide anything, and without an answer it would wait for ever.
		refusal, _ := json.Marshal(map[string]any{"type": "control_response", "response": map[string]string{
			"subtype": "error", "request_id": line.RequestID, "error": "Kami does not answer this request. Go on without it."}})
		go func() { _ = p.WriteLine(s.life, refusal) }()
	case "command_lifecycle":
		p.followed(line)
	case "system":
		p.system(line)
	case "rate_limit_event":
		if quota := line.Limits.quota(); quota.Known {
			s.tell(Event{Kind: QuotaChanged, TurnID: p.turnID(), Quota: &quota})
		}
	case "stream_event":
		if line.Helper != nil {
			break // It comes whole as well.
		}
		p.begin(line)
		p.proven()
		switch delta := line.Event.Delta; {
		case delta.Type == "text_delta" && delta.Text != "":
			s.tell(Event{Kind: Text, TurnID: p.turn.id, MessageID: line.StreamID, Text: delta.Text})
		case delta.Type == "thinking_delta" && delta.Thinking != "":
			s.tell(Event{Kind: Reasoning, TurnID: p.turn.id, MessageID: line.StreamID, Text: delta.Thinking})
		}
	case "assistant":
		p.said(line)
	case "user":
		p.repeated(line)
	case "result":
		p.finished(line, err)
	}
	p.settle()
	select {
	case p.changed <- struct{}{}:
	default:
	}
}

func (p *claudeProcess) turnID() string {
	if p.turn == nil {
		return ""
	}
	return p.turn.id
}

// begin starts a turn, unless one is running. Its id is that of the message that opened
// it. Claude also starts turns by itself, when a command in the background has ended;
// those get the id of the line that they begin with.
func (p *claudeProcess) begin(line claudeLine) {
	if p.turn != nil {
		return
	}
	id := line.UUID
	for _, opener := range append(slices.Clone(line.Messages), line.Opener, line.Command) {
		if opener != "" {
			id = opener
			break
		}
	}
	p.turn = &claudeTurn{id: id, tools: map[string]string{}}
	if at := p.find(id); at >= 0 {
		p.turn.interrupted = p.waiting[at].interrupted
	}
	p.session.tell(Event{Kind: TurnStarted, TurnID: id})
}

func (p *claudeProcess) find(message string) int {
	return slices.IndexFunc(p.waiting, func(w *claudeWaiting) bool { return w.id == message })
}

// prove reports that a message is in the conversation.
func (p *claudeProcess) prove(m *claudeWaiting) {
	if at := slices.Index(p.waiting, m); at >= 0 {
		p.waiting = slices.Delete(p.waiting, at, at+1)
		p.session.known[m.id], p.session.begun = true, true
		p.session.tell(Event{Kind: Applied, TurnID: p.turnID(), MessageID: m.id})
	}
}

// proven does so for all messages that Claude has repeated and recorded. If a message is
// nowhere in the record, though Claude goes on with it, Claude's word has to do.
func (p *claudeProcess) proven() {
	for _, waiting := range slices.Clone(p.waiting) {
		if waiting.repeated && (waiting.recorded || waiting.sought) {
			p.prove(waiting)
		}
	}
}

// claudePatience is how long Claude may take to record a message that it works on. It
// needs a tenth of a second.
const claudePatience = time.Second

// seek looks in Claude's record for the messages that a line decides about, and waits for
// them if necessary. Those of a process that was killed too early are never found; what
// became of them is told when it is certain that it has ended.
func (p *claudeProcess) seek(line claudeLine) {
	p.session.mu.Lock()
	var sought []*claudeWaiting
	for _, waiting := range p.waiting {
		decided := false
		switch line.Type {
		case "stream_event", "assistant":
			decided = line.Helper == nil && waiting.repeated
		case "result":
			decided = waiting.repeated || line.names(waiting.id) || line.aborted() && waiting.started
		case "command_lifecycle":
			decided = line.Command == waiting.id && (line.State == "completed" || line.State == "cancelled" && (waiting.repeated || waiting.started))
		}
		if decided && !waiting.recorded && !waiting.sought && !waiting.missing {
			sought = append(sought, waiting)
		}
	}
	p.session.mu.Unlock()
	for late := time.Now().Add(claudePatience); len(sought) > 0; time.Sleep(5 * time.Millisecond) {
		over := time.Now().After(late)
		gone := p.gone()
		err := p.record.refresh()
		p.session.mu.Lock()
		sought = slices.DeleteFunc(sought, func(waiting *claudeWaiting) bool {
			waiting.recorded = err == nil && p.record.holds(waiting.id)
			waiting.sought, waiting.missing = over && !gone, gone
			return waiting.recorded || over || gone
		})
		p.session.mu.Unlock()
	}
}

// names reports whether a turn answers a message.
func (l claudeLine) names(message string) bool {
	return l.Opener == message || slices.Contains(l.Messages, message)
}

// aborted reports whether a result is that of an interrupted turn.
func (l claudeLine) aborted() bool { return strings.HasPrefix(l.TerminalReason, "aborted") }

// refuse reports that a message is not in the conversation and will not be.
func (p *claudeProcess) refuse(m *claudeWaiting) {
	if at := slices.Index(p.waiting, m); at >= 0 {
		p.waiting = slices.Delete(p.waiting, at, at+1)
		p.withdrawn[m.id] = true
		event := Event{Kind: Refused, MessageID: m.id}
		if m.missing {
			event.TurnID = p.turnID()
		}
		if m.interrupted {
			event.Outcome = Cancelled
		}
		p.session.tell(event)
	}
}

// followed hears where a message is.
func (p *claudeProcess) followed(line claudeLine) {
	at := p.find(line.Command)
	switch line.State {
	case "started":
		// Of a message that Claude has had before it only says the end.
		p.begin(line)
		if at >= 0 {
			p.waiting[at].started = true
		}
	case "completed":
		if at >= 0 && (p.waiting[at].recorded || p.waiting[at].sought) {
			p.prove(p.waiting[at])
		}
	case "cancelled":
		if at >= 0 {
			p.stopped(p.waiting[at])
		}
	}
}

// stopped decides about a message whose turn was ended, perhaps before it was in the
// conversation.
func (p *claudeProcess) stopped(m *claudeWaiting) {
	switch {
	case m.recorded:
		p.prove(m)
	case m.sought || !m.started && !m.repeated:
		p.refuse(m)
	}
}

func (p *claudeProcess) answered(line claudeLine) {
	id := line.Response.RequestID
	if p.interrupts[id] {
		delete(p.interrupts, id)
		// Claude answers in the order of events, so this is the turn that it ends. When
		// the request was sent, another one may have been running.
		p.interrupted()
		var receipt struct{ Cancelled []string }
		_ = json.Unmarshal(line.Response.Response, &receipt)
		for _, message := range receipt.Cancelled {
			if at := p.find(message); at >= 0 {
				p.waiting[at].interrupted = true
				p.refuse(p.waiting[at])
			}
		}
		return
	}
	waiting, found := p.answers[id]
	if !found {
		return
	}
	delete(p.answers, id)
	answer := claudeAnswer{data: line.Response.Response}
	if line.Response.Subtype != "success" {
		answer.err = fail(ProtocolError, "Claude Code refused a request: "+p.session.secrets.hide(line.Response.Error), nil)
	}
	waiting <- answer
}

func (p *claudeProcess) system(line claudeLine) {
	s := p.session
	switch line.Subtype {
	case "init":
		if s.process == p && line.Session != "" && line.Session != s.id {
			s.id, s.begun = line.Session, false
			p.record, _ = readClaudeRecord(s.account, s.id)
			s.tell(Event{Kind: SessionOpened, Text: s.id})
		}
		for _, server := range line.Servers {
			if server.Name == "kami" && server.Status == "failed" && !p.noted {
				p.noted = true
				s.tell(Event{Kind: Notice, TurnID: p.turnID(), Text: "Claude Code could not start Kami's tools"})
			}
		}
	case "status":
		if line.Status != "" {
			p.begin(line)
		}
	case "background_tasks_changed":
		names := make([]string, 0, len(line.Tasks))
		for _, task := range line.Tasks {
			names = append(names, task.Description)
		}
		p.background = len(line.Tasks)
		s.tell(Event{Kind: Background, TurnID: p.turnID(), Running: p.background, Text: strings.Join(names, "\n")})
	case "api_retry":
		line.APIErrorStatus = line.ErrorStatus
		reason := line.Error
		if line.ErrorStatus != 0 {
			reason += " (" + strconv.Itoa(line.ErrorStatus) + ")"
		} else {
			line.APIError = "connection_failed"
			reason = "no connection to the service"
		}
		s.tell(Event{Kind: Notice, TurnID: p.turnID(), Text: fmt.Sprintf("Claude Code tries again, %d of %d: %s", line.Attempt, line.MaxRetries, reason),
			Failure: newFailure(line.failureCode(), reason)})
	case "model_fallback":
		s.tell(Event{Kind: Notice, TurnID: p.turnID(), Text: line.Content})
	}
}

// said deals with a message of the model, which comes in parts, one line for each.
func (p *claudeProcess) said(line claudeLine) {
	s := p.session
	var blocks []claudeBlock
	if json.Unmarshal(line.Message.Content, &blocks) != nil {
		text, _ := claudeText(line.Message.Content)
		blocks = []claudeBlock{{Type: "text", Text: text}}
	}
	if line.Helper == nil {
		p.begin(line)
		p.proven()
		if line.Synthetic {
			// Claude Code wrote it to say what went wrong. The result has the same text.
			text, _ := claudeText(line.Message.Content)
			line.Result = text
			p.turn.complaint = line
			return
		}
	}
	for _, block := range blocks {
		switch {
		case block.Type == "text" && block.Text != "" && line.Helper != nil:
			s.tell(Event{Kind: Reasoning, TurnID: p.turnID(), MessageID: line.Message.ID, ToolID: *line.Helper, Text: block.Text})
		case block.Type == "text" && block.Text != "":
			p.turn.said = true
			s.tell(Event{Kind: Said, TurnID: p.turn.id, MessageID: line.Message.ID, Text: block.Text})
		case block.ID != "" && block.Name != "":
			if p.turn != nil {
				p.turn.tools[block.ID] = block.Name
			}
			s.tell(Event{Kind: ToolStarted, TurnID: p.turnID(), ToolID: block.ID, Label: block.Name, Text: s.secrets.shortened(claudeCall(block.Input))})
		}
	}
	if usage := line.Message.Usage; usage != nil && line.Helper == nil {
		p.turn.context = usage.Input + usage.Written + usage.Cached + usage.Output
	}
}

// claudeCall says what a call is about.
func claudeCall(input json.RawMessage) string {
	var fields map[string]any
	_ = json.Unmarshal(input, &fields)
	for _, name := range []string{"command", "file_path", "notebook_path", "path", "url", "query", "pattern", "skill", "description", "prompt"} {
		if text, ok := fields[name].(string); ok && text != "" {
			return text
		}
	}
	return string(input)
}

// repeated deals with the messages of the user's side: ours, which Claude repeats, and
// the results of tools.
func (p *claudeProcess) repeated(line claudeLine) {
	if line.Replay {
		if at := p.find(line.UUID); at >= 0 {
			p.waiting[at].repeated = true
		}
		return
	}
	var blocks []claudeBlock
	if json.Unmarshal(line.Message.Content, &blocks) != nil {
		return
	}
	for _, block := range blocks {
		if block.Type != "tool_result" {
			continue
		}
		event := Event{Kind: ToolEnded, TurnID: p.turnID(), ToolID: block.Call, Outcome: Completed}
		if block.IsError {
			event.Outcome = Failed
		}
		if p.turn != nil {
			event.Label = p.turn.tools[block.Call]
			delete(p.turn.tools, block.Call)
		}
		text, _ := claudeText(block.Content)
		event.Text = p.session.secrets.shortened(text)
		p.session.tell(event)
	}
}

func (p *claudeProcess) finished(line claudeLine, unreadable error) {
	s := p.session
	if s.process != p {
		// It could not start, and says why.
		p.refusal = strings.Join(append(line.Errors, line.Result), "\n")
		return
	}
	p.begin(line)
	for _, waiting := range slices.Clone(p.waiting) {
		named := waiting.repeated || line.names(waiting.id)
		switch {
		case line.aborted() && (named || waiting.started):
			p.stopped(waiting)
		case named && (waiting.recorded || waiting.sought):
			p.prove(waiting)
		}
	}
	turn := p.turn
	// Calls that were cut off have no result.
	for _, id := range slices.Sorted(maps.Keys(turn.tools)) {
		s.tell(Event{Kind: ToolEnded, TurnID: turn.id, ToolID: id, Label: turn.tools[id], Outcome: Cancelled})
	}
	if usage := line.Usage; usage != nil {
		s.tell(Event{Kind: UsageChanged, TurnID: turn.id, Usage: &Usage{Input: usage.Input + usage.Written, CachedInput: usage.Cached, Output: usage.Output, Context: turn.context}})
	}
	event := Event{Kind: TurnEnded, TurnID: turn.id, Outcome: Completed}
	switch {
	case unreadable != nil:
		event.Outcome, event.Failure = Failed, newFailure(ProtocolError, "Claude Code ended the turn in a way that Kami could not read: "+p.unreadable)
	case line.IsError && line.ended(turn):
		event.Outcome = Cancelled
	case line.IsError:
		event.Outcome, event.Failure = Failed, line.failure(turn.complaint)
	default:
		// An answer can come without a message of the model, from a command of Claude's.
		if !turn.said && line.Result != "" {
			s.tell(Event{Kind: Said, TurnID: turn.id, MessageID: line.UUID, Text: line.Result})
		}
	}
	p.turn = nil
	s.tell(event)
}

// ended reports whether a turn ended because Kami asked for it. That it asked is not
// enough: the turn can have failed on its own before.
func (l claudeLine) ended(turn *claudeTurn) bool {
	if l.TerminalReason != "" {
		return turn.interrupted && l.aborted()
	}
	return turn.interrupted && l.Subtype == "error_during_execution" && l.APIError == "" && l.APIErrorStatus == 0
}

func (l claudeLine) failure(complaint claudeLine) *enginebridge.Error {
	if l.Error == "" {
		l.Error = complaint.Error
	}
	text := l.Result
	if text == "" {
		text = strings.Join(l.Errors, "\n")
	}
	if text == "" {
		text = complaint.Result
	}
	if text == "" {
		text = strings.TrimSpace("Claude Code ended the turn early: " + l.Subtype + " " + l.TerminalReason)
	}
	return newFailure(l.failureCode(), text)
}

// failureCode sorts failures by what Kami can do about them.
func (l claudeLine) failureCode() string {
	switch {
	case l.APIError == "usage_limit_reached" || l.Error == "billing_error" || l.APIErrorType == "billing_error" || l.APIErrorStatus == 402:
		return QuotaUsedUp
	case l.APIError == "no_credential" || l.Error == "authentication_failed" || l.APIErrorStatus == 401 || l.APIErrorStatus == 403:
		return SignInNeeded
	case l.APIErrorStatus == 429 || l.Error == "rate_limit":
		return RateLimited
	case l.Error == "model_not_found" || l.APIErrorStatus == 404:
		return ModelUnavailable
	case slices.Contains([]string{"blocking_limit", "prompt_too_long", "rapid_refill_breaker_tripped"}, l.TerminalReason) || l.APIErrorStatus == 413:
		return ContextFull
	case l.APIError == "connection_failed":
		return NetworkDown
	case l.APIErrorStatus >= 500 || l.Error == "server_error" || l.Error == "overloaded":
		return Unavailable
	}
	return ExecutionFailed
}

func (l claudeLimits) quota() Quota {
	quota := Quota{CheckedAt: time.Now()}
	for name, window := range l.Windows {
		quota.add(name, window.Utilization*100, time.Unix(window.ResetsAt, 0))
	}
	if _, listed := l.Windows[l.Kind]; !listed && l.Kind != "" && l.ResetsAt != 0 {
		percent := 0.0
		if l.Utilization != nil {
			percent = *l.Utilization * 100
		} else if l.Status == "rejected" {
			percent = 100
		}
		quota.add(l.Kind, percent, time.Unix(l.ResetsAt, 0))
	}
	quota.Known = len(quota.Windows) > 0
	// Some accounts go on for money when a window is full, and one for a single kind of
	// model leaves the others.
	quota.Blocked = l.Status == "rejected" && !l.UsingOverage && (l.Kind == "five_hour" || l.Kind == "seven_day")
	return quota
}
