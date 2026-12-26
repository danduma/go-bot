package sessionformat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	// ChatReactionEvent is the owner's reaction to one of Kami's messages. It is
	// written as ignorable: it is no part of the conversation, and a reader that
	// does not know it may skip it.
	ChatReactionEvent = "chat/reaction"
	// ChatContextSource marks the note that tells the model about reactions and
	// quotes. Chats do not show it.
	ChatContextSource = "chat-context"
	// ChatMarksView is the key of ChatMarks in HistoryWindow.Views.
	ChatMarksView = "chatMarks"

	ReactionByUser = "user"
	ReactionByKami = "kami"

	maxQuoteRunes = 500
)

var (
	ErrInvalidReaction     = errors.New("a reaction is one emoji")
	ErrChatMessageNotFound = errors.New("chat message not found")
)

// MessageQuote is the message that an owner's message answers. It is saved as
// source.replyTo of that message, with its text, so that it can be shown when
// the quoted message is not loaded.
type MessageQuote struct {
	MessageID string `json:"messageId"`
	Role      string `json:"role"`
	Text      string `json:"text"`
}

// MessageReaction is the one emoji that a side has on a message now.
type MessageReaction struct {
	MessageID string `json:"messageId"`
	By        string `json:"by"`
	Emoji     string `json:"emoji"`
	Time      int64  `json:"time"`
}

// MessageChoice is the offered answer that the owner picked.
type MessageChoice struct {
	MessageID string `json:"messageId"`
	Option    string `json:"option"`
}

// MessageLink leads from a message to the one in another chat that it is about. The
// Host sets it as source.delivery.link of the message that Kami's own one answers, so
// it does not depend on what the model writes.
type MessageLink struct {
	Topic     string `json:"topic"`
	Title     string `json:"title"`
	SessionID string `json:"sessionId"`
	// MessageID is how clients name the message. It is empty if Kami wrote nothing there.
	MessageID string `json:"messageId,omitempty"`
	Seq       uint64 `json:"seq"`
}

// MessageUpdate is the later message in the same chat that corrects or adds to an
// answer. The Host names that answer in source.delivery.corrects.
type MessageUpdate struct {
	MessageID string `json:"messageId"`
	Seq       uint64 `json:"seq"`
}

// ChatMarks is what a chat draws on its messages. An answer of several steps is
// one bubble in every client, named after its first visible step; marks use that
// name.
type ChatMarks struct {
	Reactions []MessageReaction `json:"reactions"`
	Choices   []MessageChoice   `json:"choices"`
	// Links are by the message that has the link.
	Links map[string]MessageLink `json:"links"`
	// Updates are by the message that a later one corrects or adds to.
	Updates map[string]MessageUpdate `json:"updates"`
	// Changed gives the event that last changed the marks of a message, also
	// when that took the last one away. A client that was gone asks for later ones.
	Changed map[string]uint64 `json:"changed"`
	// Asked is the owner's message that the open turn answers. A reaction Kami
	// is writing now goes there.
	Asked string `json:"asked,omitempty"`
	// Replies are Kami's messages with something to read, each by the event that
	// last added to it. The later ones than the owner has read are unread.
	Replies []uint64 `json:"replies"`
	// LastMessageAt is when either side last wrote, in Unix milliseconds.
	LastMessageAt int64 `json:"lastMessageAt,omitempty"`
}

// ChatReaction is the saved data of a ChatReactionEvent. A nonempty emoji is
// the owner's answer to MessageID, also for proactive message outcomes. An empty
// emoji takes the reaction back. Text is the start of the message it is on.
type ChatReaction struct {
	MessageID string `json:"messageId"`
	Emoji     string `json:"emoji"`
	Text      string `json:"text"`
}

// chatNote is something the owner did that the model has not been told yet.
type chatNote struct {
	seq      uint64
	reaction *ChatReaction
	quote    *MessageQuote
	message  string // the owner's words that came with the quote
}

type chatMarksState struct {
	marks    ChatMarks           // Asked stays empty here
	bubble   string              // the answer being written
	asked    string              // the owner's message it answers
	link     *MessageLink        // what the answer being written is about
	corrects string              // the earlier answer that it corrects
	replied  string              // the answer that the last of marks.Replies is about
	offer    string              // the latest answer, whose options the next message can pick
	bubbles  map[string]string   // each step of an answer, to its bubble
	options  map[string][]string // by bubble
	notes    []chatNote
	told     map[string]string // the reactions the model knows, by message
}

type chatContent []struct{ Type, Text, Name string }

func (c chatContent) text() string {
	var parts []string
	for _, block := range c {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// visible follows what clients draw. A step that only thinks has no bubble.
func (c chatContent) visible() bool {
	for _, block := range c {
		switch block.Type {
		case "text", "image", "file":
			return true
		case "tool-call":
			if block.Name != "ask_user_question" {
				return true
			}
		}
	}
	return false
}

// readable leaves out a step that only uses tools or reacts with an emoji.
func (c chatContent) readable() bool {
	return strings.TrimSpace(SplitReply(c.text()).Text) != "" ||
		slices.ContainsFunc(c, func(block struct{ Type, Text, Name string }) bool {
			return block.Type == "image" || block.Type == "file"
		})
}

type chatInput struct {
	ID     string
	Source struct {
		Kind       string
		ReplyTo    *MessageQuote
		ThroughSeq uint64
		Delivery   struct {
			Link     *MessageLink
			Corrects string
		}
	}
	Content chatContent
}

type chatAnswer struct {
	Message struct {
		ID      string
		Content chatContent
	}
}

var chatMarksDefinition = ProjectionDefinition[chatMarksState]{Key: ChatMarksView, Version: 1,
	Init: func(Header, uint64) chatMarksState {
		return chatMarksState{marks: ChatMarks{Changed: make(map[string]uint64), Links: make(map[string]MessageLink), Updates: make(map[string]MessageUpdate)},
			bubbles: make(map[string]string), options: make(map[string][]string), told: make(map[string]string)}
	},
	Apply: func(s chatMarksState, e Event) (chatMarksState, error) {
		// Compaction rewrites what the model sees, not what was said.
		if isSurfaceReplace(e.SurfaceOp) {
			return s, nil
		}
		switch e.Type {
		case "turn/start":
			s.bubble, s.asked, s.link, s.corrects = "", "", nil, ""
		case "user/message":
			var input chatInput
			if json.Unmarshal(e.Data, &input) == nil {
				s.input(e, input)
			}
		case "assistant/message":
			var answer chatAnswer
			if json.Unmarshal(e.Data, &answer) == nil {
				s.answer(e, answer)
			}
		case ChatReactionEvent:
			var reaction ChatReaction
			if json.Unmarshal(e.Data, &reaction) == nil && reaction.MessageID != "" {
				s.react(e.Seq, MessageReaction{MessageID: reaction.MessageID, By: ReactionByUser, Emoji: reaction.Emoji, Time: e.Time})
				s.notes = append(s.notes, chatNote{seq: e.Seq, reaction: &reaction})
			}
		}
		return s, nil
	},
	View: func(s chatMarksState) (json.RawMessage, error) { return json.Marshal(s.view()) },
}

// view is detached from the state.
func (s chatMarksState) view() ChatMarks {
	return ChatMarks{Reactions: append([]MessageReaction{}, s.marks.Reactions...), Choices: append([]MessageChoice{}, s.marks.Choices...),
		Changed: maps.Clone(s.marks.Changed), Links: maps.Clone(s.marks.Links), Updates: maps.Clone(s.marks.Updates), Asked: s.asked,
		Replies: append([]uint64{}, s.marks.Replies...), LastMessageAt: s.marks.LastMessageAt}
}

func (s *chatMarksState) input(e Event, input chatInput) {
	switch input.Source.Kind {
	case "user":
	case "agent-message":
		if link := input.Source.Delivery.Link; link != nil {
			s.link = link
		}
		if corrects := input.Source.Delivery.Corrects; corrects != "" {
			s.corrects = corrects
		}
		return
	case "schedule", "goal":
		// Shown as a line of its own, so the next answer is a new bubble.
		s.bubble, s.asked = "", ""
		return
	case ChatContextSource:
		s.tell(input.Source.ThroughSeq)
		return
	default:
		return
	}
	s.marks.LastMessageAt = e.Time
	text := strings.TrimSpace(input.Content.text())
	target := s.offer
	if quote := input.Source.ReplyTo; quote != nil {
		target = s.bubbles[quote.MessageID]
		s.notes = append(s.notes, chatNote{seq: e.Seq, quote: quote, message: shortened(text)})
	}
	// A tapped answer is sent as an ordinary message. Typing the same words
	// chooses it too.
	if slices.Contains(s.options[target], text) {
		s.choose(e.Seq, MessageChoice{MessageID: target, Option: text})
	}
	s.bubble, s.offer, s.asked = "", "", input.ID
}

func (s *chatMarksState) answer(e Event, answer chatAnswer) {
	message := answer.Message
	if message.ID == "" || !message.Content.visible() {
		return
	}
	if s.bubble == "" {
		s.bubble = message.ID
	}
	s.bubbles[message.ID] = s.bubble
	text := message.Content.text()
	if message.Content.readable() {
		if s.replied != s.bubble {
			s.marks.Replies = append(s.marks.Replies, 0)
		}
		s.replied, s.marks.Replies[len(s.marks.Replies)-1], s.marks.LastMessageAt = s.bubble, e.Seq, e.Time
		if s.link != nil {
			s.marks.Links[s.bubble], s.marks.Changed[s.bubble], s.link = *s.link, e.Seq, nil
		}
		if s.corrects != "" {
			s.marks.Updates[s.corrects], s.marks.Changed[s.corrects], s.corrects = MessageUpdate{MessageID: s.bubble, Seq: e.Seq}, e.Seq, ""
		}
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	parts := SplitReply(text)
	s.offer = s.bubble
	if len(parts.Options) > 0 {
		s.options[s.bubble] = parts.Options
	} else {
		delete(s.options, s.bubble)
	}
	if parts.Reaction != "" && s.asked != "" {
		s.react(e.Seq, MessageReaction{MessageID: s.asked, By: ReactionByKami, Emoji: parts.Reaction, Time: e.Time})
	}
}

func (s *chatMarksState) react(seq uint64, reaction MessageReaction) {
	s.marks.Changed[reaction.MessageID] = seq
	index := slices.IndexFunc(s.marks.Reactions, func(r MessageReaction) bool {
		return r.MessageID == reaction.MessageID && r.By == reaction.By
	})
	switch {
	case index < 0 && reaction.Emoji != "":
		s.marks.Reactions = append(s.marks.Reactions, reaction)
	case index >= 0 && reaction.Emoji == "":
		s.marks.Reactions = slices.Delete(s.marks.Reactions, index, index+1)
	case index >= 0:
		s.marks.Reactions[index] = reaction
	}
}

func (s *chatMarksState) choose(seq uint64, choice MessageChoice) {
	s.marks.Changed[choice.MessageID] = seq
	index := slices.IndexFunc(s.marks.Choices, func(c MessageChoice) bool { return c.MessageID == choice.MessageID })
	if index < 0 {
		s.marks.Choices = append(s.marks.Choices, choice)
	} else {
		s.marks.Choices[index] = choice
	}
}

func (s *chatMarksState) tell(through uint64) {
	var rest []chatNote
	for _, note := range s.notes {
		switch {
		case note.seq > through:
			rest = append(rest, note)
		case note.reaction != nil && note.reaction.Emoji != "":
			s.told[note.reaction.MessageID] = note.reaction.Emoji
		case note.reaction != nil:
			delete(s.told, note.reaction.MessageID)
		}
	}
	s.notes = rest
}

// contextText says what the model has not heard yet. Only the last of several
// reactions to one message counts, and only if the model does not know it.
func (s chatMarksState) contextText() string {
	last := make(map[string]uint64)
	for _, note := range s.notes {
		if note.reaction != nil {
			last[note.reaction.MessageID] = note.seq
		}
	}
	var lines []string
	for _, note := range s.notes {
		if quote := note.quote; quote != nil {
			whose := "your earlier message"
			if quote.Role == "user" {
				whose = "their own earlier message"
			}
			lines = append(lines, fmt.Sprintf("- The user's message %q replies to %s: %q", note.message, whose, quote.Text))
			continue
		}
		reaction := note.reaction
		if last[reaction.MessageID] != note.seq || reaction.Emoji == s.told[reaction.MessageID] {
			continue
		}
		if reaction.Emoji == "" {
			lines = append(lines, fmt.Sprintf("- The user took back their reaction to your message: %q", reaction.Text))
		} else {
			lines = append(lines, fmt.Sprintf("- The user reacted with %s to your message: %q", reaction.Emoji, reaction.Text))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "In the chat, besides writing (a reaction needs no answer of its own):\n" + strings.Join(lines, "\n")
}

func readChatMarks[R any](s *LiveSession, cut ProjectionCut, selectValue func(chatMarksState) R) (R, error) {
	return ReadProjection(ProjectionHandle[chatMarksState]{s, &chatMarksDefinition}, cut, selectValue)
}

// ChatMarks gives the reactions and choices of the whole chat.
func (s *LiveSession) ChatMarks(cut ProjectionCut) (ChatMarks, error) {
	return readChatMarks(s, cut, chatMarksState.view)
}

// FoldChatMarks reads the marks from a complete list of events.
func FoldChatMarks(events []Event) (ChatMarks, error) {
	state := chatMarksDefinition.Init(Header{}, 0)
	for _, event := range events {
		var err error
		if state, err = chatMarksDefinition.Apply(state, event); err != nil {
			return ChatMarks{}, err
		}
	}
	return state.view(), nil
}

// ChatContextMessage is the user/message that tells the model about new
// reactions and quotes, or nil when there is nothing to tell. Storing it is what
// marks them as told. Anything that happens in between waits for the next one.
func (s *LiveSession) ChatContextMessage(id string) (json.RawMessage, error) {
	type pending struct {
		text    string
		through uint64
	}
	note, err := readChatMarks(s, LiveCut, func(state chatMarksState) pending {
		if len(state.notes) == 0 {
			return pending{}
		}
		state.notes = s.cutNotesLocked(state)
		return pending{state.contextText(), state.notes[len(state.notes)-1].seq}
	})
	if err != nil || note.text == "" {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"id": id, "role": "user",
		"source":  map[string]any{"kind": ChatContextSource, "throughSeq": note.through},
		"content": []any{map[string]string{"type": "text", "text": note.text}},
	})
}

// cutNotesLocked takes out the quoted text of messages that Kami has to forget.
func (s *LiveSession) cutNotesLocked(state chatMarksState) []chatNote {
	cuts := s.forgotten.Cuts(s.header.ID)
	if cuts == nil {
		return state.notes
	}
	gone := make(map[string]bool)
	for id := range cuts.Queued {
		gone[id] = true
	}
	for seq, cut := range cuts.Seqs {
		if !cut.Message || seq >= uint64(len(s.events)) {
			continue
		}
		if message, _, err := eventMessage(s.events[seq]); err == nil {
			id := forgottenID(message)
			gone[id] = true
			if bubble := state.bubbles[id]; bubble != "" {
				gone[bubble] = true
			}
		}
	}
	notes := slices.Clone(state.notes)
	for index := range notes {
		note := &notes[index]
		if note.quote != nil {
			if _, found := cuts.of(note.seq, "user/message", s.events[note.seq].Data); found {
				note.message = ForgottenText
			}
			if gone[note.quote.MessageID] {
				quote := *note.quote
				quote.Text = ForgottenText
				note.quote = &quote
			}
		}
		if note.reaction != nil && gone[note.reaction.MessageID] {
			reaction := *note.reaction
			reaction.Text = ForgottenText
			note.reaction = &reaction
		}
	}
	return notes
}

// React sets the owner's reaction to one of Kami's messages. An empty emoji
// takes it back. The caller flushes, as after every Append. Repeating the same
// reaction stores nothing new.
func (s *LiveSession) React(messageID, emoji string) error {
	if emoji != "" && !isEmoji(emoji) {
		return ErrInvalidReaction
	}
	quote, err := s.QuoteMessage(messageID)
	if err != nil {
		return err
	}
	if quote.Role != "assistant" {
		return ErrChatMessageNotFound
	}
	marks, err := s.ChatMarks(LiveCut)
	if err != nil {
		return err
	}
	current := ""
	for _, reaction := range marks.Reactions {
		if reaction.MessageID == quote.MessageID && reaction.By == ReactionByUser {
			current = reaction.Emoji
		}
	}
	if current == emoji {
		return nil
	}
	data, err := json.Marshal(ChatReaction{MessageID: quote.MessageID, Emoji: emoji, Text: quote.Text})
	if err != nil {
		return err
	}
	_, err = s.Append(EventInput{Type: ChatReactionEvent, Data: data, Ignorable: true})
	return err
}

// QuoteMessage finds a message that the chat shows. For an answer of several
// steps it gives the last text, which is the answer itself. The text has no
// markers, and is empty for a message that only shows files or tools.
func (s *LiveSession) QuoteMessage(messageID string) (MessageQuote, error) {
	type answer struct {
		bubble string
		steps  map[string]bool
	}
	found, err := readChatMarks(s, LiveCut, func(state chatMarksState) answer {
		result := answer{bubble: state.bubbles[messageID], steps: make(map[string]bool)}
		for step, bubble := range state.bubbles {
			if result.bubble != "" && bubble == result.bubble {
				result.steps[step] = true
			}
		}
		return result
	})
	if err != nil {
		return MessageQuote{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := len(s.events) - 1; index >= 0; index-- {
		event := s.events[index]
		switch {
		case isSurfaceReplace(event.SurfaceOp):
		case event.Type == "assistant/message" && found.bubble != "":
			var row chatAnswer
			if json.Unmarshal(event.Data, &row) != nil || !found.steps[row.Message.ID] {
				continue
			}
			if text := strings.TrimSpace(SplitReply(row.Message.Content.text()).Text); text != "" {
				return MessageQuote{MessageID: found.bubble, Role: "assistant", Text: shortened(text)}, nil
			}
		case event.Type == "user/message" && found.bubble == "" && bytes.Contains(event.Data, []byte(messageID)):
			var row chatInput
			if json.Unmarshal(event.Data, &row) == nil && row.ID == messageID && row.Source.Kind == "user" {
				return MessageQuote{MessageID: messageID, Role: "user", Text: shortened(strings.TrimSpace(row.Content.text()))}, nil
			}
		}
	}
	if found.bubble != "" {
		return MessageQuote{MessageID: found.bubble, Role: "assistant"}, nil
	}
	return MessageQuote{}, ErrChatMessageNotFound
}

func shortened(text string) string {
	runes := []rune(text)
	if len(runes) <= maxQuoteRunes {
		return text
	}
	return string(runes[:maxQuoteRunes]) + "…"
}
