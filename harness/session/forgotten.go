package sessionformat

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// Journals are append-only and the owner keeps their whole chat. What they asked
// Kami to forget is therefore taken out where the model's view is built: cuts say,
// by event, what the model gets instead. They hold what is left, never what is gone.

// ForgottenText stands where a message was.
const ForgottenText = "Removed at the owner's request"

// ForgottenPhrases find a fact in a text. memory.Phrases implements it.
type ForgottenPhrases interface {
	In(text string) bool
	Cut(text string) (rest string, removed []string)
}

// ForgottenMatch is one place in a chat that holds the fact. Queued messages have
// no Seq yet.
type ForgottenMatch struct {
	Seq  uint64 `json:"seq"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

const (
	ForgottenMessage    = "message"
	ForgottenToolCall   = "tool call"
	ForgottenToolResult = "tool result"
	ForgottenSummary    = "summary"
	ForgottenContext    = "context" // what the Host wrote for the model, such as recalled notes
	ForgottenQueued     = "queued"
	ForgottenTitle      = "title"
	ForgottenGoal       = "goal"
)

// ForgottenCut is what the model sees of one message. Any cut also drops the
// provider's own copy of the message.
type ForgottenCut struct {
	Message bool           `json:"message,omitempty"` // everything but the tool calls is gone
	Calls   []string       `json:"calls,omitempty"`   // tool calls without their arguments
	Text    map[int]string `json:"text,omitempty"`    // what is left of a text, by content block
	Goal    string         `json:"goal,omitempty"`    // what a goal's objective, or why it is blocked, says instead
}

// ForgottenCuts are the cuts of one chat. They never change: a new cut makes new ones.
type ForgottenCuts struct {
	Seqs map[uint64]ForgottenCut `json:"seqs,omitempty"`
	// Queued messages, by ID, get their event when their turn starts.
	Queued map[string]ForgottenCut `json:"queued,omitempty"`
}

func (c *ForgottenCuts) of(seq uint64, eventType string, message json.RawMessage) (ForgottenCut, bool) {
	if c == nil {
		return ForgottenCut{}, false
	}
	cut, found := c.Seqs[seq]
	if !found && eventType == "user/message" && len(c.Queued) != 0 {
		cut, found = c.Queued[forgottenID(message)]
	}
	return cut, found
}

func forgottenID(message json.RawMessage) string {
	var identity struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(message, &identity)
	return identity.ID
}

// apply gives the message that the model sees. Tool calls keep their place and ID,
// so that each result still has its call.
func (c ForgottenCut) apply(raw json.RawMessage) json.RawMessage {
	var message map[string]json.RawMessage
	var blocks []map[string]json.RawMessage
	// Stored messages are objects with a list of blocks; the surface has checked that.
	if json.Unmarshal(raw, &message) != nil || message == nil {
		message = make(map[string]json.RawMessage)
	}
	_ = json.Unmarshal(message["content"], &blocks)
	kept := make([]map[string]json.RawMessage, 0, len(blocks))
	placeholder := map[string]json.RawMessage{"type": jsonString("text"), "text": jsonString(ForgottenText)}
	placed := false
	for index, block := range blocks {
		text, shortened := c.Text[index]
		switch {
		case string(block["type"]) == `"tool-call"`:
			var id string
			_ = json.Unmarshal(block["id"], &id)
			if slices.Contains(c.Calls, id) {
				block["arguments"] = jsonString("{}")
			}
		case c.Message && placed, shortened && strings.TrimSpace(text) == "":
			continue
		case c.Message:
			block, placed = placeholder, true
		case shortened:
			block["text"] = jsonString(text)
		}
		kept = append(kept, block)
	}
	if len(kept) == 0 {
		kept = append(kept, placeholder)
	}
	message["content"], _ = json.Marshal(kept)
	delete(message, "providerReplay")
	// A record of recalled notes repeats them beside the text.
	var source map[string]json.RawMessage
	if json.Unmarshal(message["source"], &source) == nil && source["result"] != nil {
		delete(source, "result")
		message["source"], _ = json.Marshal(source)
	}
	result, _ := json.Marshal(message)
	return result
}

// eventData is the data of the event with the cut message in it. The raw stream and
// the metadata of a tool result repeat the content and go.
func (c ForgottenCut) eventData(event Event, message json.RawMessage) json.RawMessage {
	message = c.apply(message)
	if event.Type == "user/message" {
		return message
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(event.Data, &data) != nil || data == nil {
		data = make(map[string]json.RawMessage)
	}
	data["message"] = message
	delete(data, "meta")
	if data["stream"] != nil {
		data["stream"] = json.RawMessage(`[]`)
	}
	result, _ := json.Marshal(data)
	return result
}

// ModelEvents gives a journal's messages as the model may see them. Events that are
// not messages stay as they are and must not be shown to a model.
func ModelEvents(events []Event, cuts *ForgottenCuts) []Event {
	if cuts == nil {
		return events
	}
	out := slices.Clone(events)
	for index, event := range out {
		if !surfaceEligible(event.Type) {
			continue
		}
		message, _, err := eventMessage(event)
		if err != nil {
			continue
		}
		if cut, found := cuts.of(event.Seq, event.Type, message); found {
			out[index].Data = cut.eventData(event, message)
		}
	}
	return out
}

// find looks for the phrases in what the model can still see of these events and of
// the messages that wait, and gives the cuts that take them out.
func (c *ForgottenCuts) find(events []Event, waiting []json.RawMessage, phrases ForgottenPhrases) (*ForgottenCuts, []ForgottenMatch) {
	next := &ForgottenCuts{Seqs: make(map[uint64]ForgottenCut), Queued: make(map[string]ForgottenCut)}
	if c != nil {
		maps.Copy(next.Seqs, c.Seqs)
		maps.Copy(next.Queued, c.Queued)
	}
	var matches []ForgottenMatch
	title := ForgottenMatch{Kind: ForgottenTitle}
	for _, event := range events {
		if event.Type == "session/title" {
			var data SessionTitle
			if json.Unmarshal(event.Data, &data) == nil && data.Title != "" {
				title.Seq, title.Text = event.Seq, data.Title
			}
			continue
		}
		if event.Type == "goal/change" {
			if cut, match, found := next.Seqs[event.Seq].searchGoal(event.Data, phrases); found {
				next.Seqs[event.Seq] = cut
				match.Seq = event.Seq
				matches = append(matches, match)
			}
			continue
		}
		if !surfaceEligible(event.Type) {
			continue
		}
		message, _, err := eventMessage(event)
		if err != nil {
			continue
		}
		before, known := next.of(event.Seq, event.Type, message)
		kind, sentences := forgottenKind(event.Type, message)
		cut, found := before.search(message, known, kind, sentences, phrases)
		if len(found) == 0 {
			continue
		}
		next.Seqs[event.Seq] = cut
		for _, match := range found {
			match.Seq = event.Seq
			matches = append(matches, match)
		}
	}
	for _, message := range waiting {
		id := forgottenID(message)
		before, known := next.Queued[id]
		// The owner still wants an answer, so only the sentence goes.
		if cut, found := before.search(message, known, ForgottenQueued, true, phrases); len(found) != 0 {
			next.Queued[id] = cut
			matches = append(matches, found...)
		}
	}
	if title.Text != "" && phrases.In(title.Text) {
		matches = append(matches, title)
	}
	return next, matches
}

// searchGoal extends the cut of a goal change that says something new. The others
// repeat the text of an earlier one, whose cut counts for them; see ModelGoal.
func (c ForgottenCut) searchGoal(data json.RawMessage, phrases ForgottenPhrases) (ForgottenCut, ForgottenMatch, bool) {
	change, err := DecodeGoalChange(data)
	if err != nil {
		return c, ForgottenMatch{}, false
	}
	var text string
	switch change.Operation {
	case "create", "edit":
		text = change.Goal.Objective
	case "block":
		text = change.Goal.BlockedReason.Message
	}
	if c.Goal != "" {
		text = c.Goal
	}
	if !phrases.In(text) {
		return c, ForgottenMatch{}, false
	}
	left, removed := phrases.Cut(text)
	if c.Goal = strings.TrimSpace(left); c.Goal == "" {
		c.Goal = ForgottenText
	}
	return c, ForgottenMatch{Kind: ForgottenGoal, Text: strings.Join(removed, "\n")}, true
}

// forgottenKind tells whether only sentences go. What somebody wrote and what a tool
// gave goes as a whole. Summaries and what the Host wrote hold other facts too.
func forgottenKind(eventType string, message json.RawMessage) (kind string, sentences bool) {
	switch eventType {
	case "system/message", "developer/message":
		return ForgottenContext, true
	case "tool/result":
		return ForgottenToolResult, false
	}
	var value struct{ Source struct{ Kind string } }
	_ = json.Unmarshal(message, &value)
	switch value.Source.Kind {
	case "compact-checkpoint":
		return ForgottenSummary, true
	case "memory-recall", "runtime-context", "time-context", "agent-instructions", "skill-catalog", "skill-invocation", "repeat-tool-reminder", ChatContextSource:
		return ForgottenContext, true
	}
	return ForgottenMessage, false
}

// search extends the cut of one message. known tells whether it had one before.
func (c ForgottenCut) search(raw json.RawMessage, known bool, kind string, sentences bool, phrases ForgottenPhrases) (ForgottenCut, []ForgottenMatch) {
	var message struct {
		Content        []json.RawMessage `json:"content"`
		ProviderReplay json.RawMessage   `json:"providerReplay"`
	}
	if json.Unmarshal(raw, &message) != nil {
		return c, nil
	}
	next := ForgottenCut{Message: c.Message, Calls: slices.Clone(c.Calls), Text: maps.Clone(c.Text)}
	var found []ForgottenMatch
	var said []string
	gone := false
	for index, rawBlock := range message.Content {
		var block struct {
			Type, Text, ID, Arguments string
			Attachment                struct{ Name string }
		}
		_ = json.Unmarshal(rawBlock, &block)
		text := block.Text
		if left, shortened := c.Text[index]; shortened {
			text = left
		}
		switch {
		case block.Type == "tool-call":
			if !slices.Contains(c.Calls, block.ID) && phrasesIn(block.Arguments, phrases) {
				next.Calls = append(next.Calls, block.ID)
				found = append(found, ForgottenMatch{Kind: ForgottenToolCall, Text: block.Arguments})
			}
		case c.Message:
		case block.Type == "reasoning", block.Type == "text" && sentences:
			if !phrases.In(text) {
				continue
			}
			left, removed := phrases.Cut(text)
			if next.Text == nil {
				next.Text = make(map[int]string)
			}
			next.Text[index] = left
			found = append(found, ForgottenMatch{Kind: kind, Text: strings.Join(removed, "\n")})
		case block.Type == "text":
			said = append(said, text)
		default: // A file or picture can be named after the fact.
			if phrasesIn(string(rawBlock), phrases) {
				gone = true
				said = append(said, block.Attachment.Name)
			}
		}
	}
	whole := strings.Join(said, "\n")
	if gone || phrasesIn(whole, phrases) {
		next.Message = true
		found = append(found, ForgottenMatch{Kind: kind, Text: whole})
	}
	if !known && len(found) == 0 && phrasesIn(string(message.ProviderReplay), phrases) {
		found = append(found, ForgottenMatch{Kind: kind})
	}
	return next, found
}

// phrasesIn also looks inside JSON, where a text can be written with escapes.
func phrasesIn(text string, phrases ForgottenPhrases) bool {
	if text == "" {
		return false
	}
	if phrases.In(text) {
		return true
	}
	if start := strings.TrimSpace(text); !strings.HasPrefix(start, "{") && !strings.HasPrefix(start, "[") {
		return false
	}
	var value any
	return json.Unmarshal([]byte(text), &value) == nil && phrasesInValue(value, phrases)
}

func phrasesInValue(value any, phrases ForgottenPhrases) bool {
	switch value := value.(type) {
	case string:
		return phrasesIn(value, phrases)
	case []any:
		return slices.ContainsFunc(value, func(item any) bool { return phrasesInValue(item, phrases) })
	case map[string]any:
		for key, item := range value {
			if phrases.In(key) || phrasesInValue(item, phrases) {
				return true
			}
		}
	}
	return false
}
