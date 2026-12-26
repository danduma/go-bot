package httpapi

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"kami/harness/agent"
	"kami/harness/session"
)

// chatMark is everything drawn on one message. An empty one says that the last
// reaction was taken back.
type chatMark struct {
	User   string `json:"user,omitempty"`
	Kami   string `json:"kami,omitempty"`
	Choice string `json:"choice,omitempty"`
	// Link is the message in a topic that this one is about.
	Link *sessionformat.MessageLink `json:"link,omitempty"`
	// Updated is the later message that corrects or adds to this one.
	Updated *sessionformat.MessageUpdate `json:"updated,omitempty"`
}

func selectMarks(marks sessionformat.ChatMarks, keep func(id string, changed uint64) bool) map[string]chatMark {
	selected := make(map[string]chatMark)
	for id, changed := range marks.Changed {
		if keep(id, changed) {
			selected[id] = chatMark{}
		}
	}
	for _, reaction := range marks.Reactions {
		if mark, ok := selected[reaction.MessageID]; ok {
			if reaction.By == sessionformat.ReactionByKami {
				mark.Kami = reaction.Emoji
			} else {
				mark.User = reaction.Emoji
			}
			selected[reaction.MessageID] = mark
		}
	}
	for _, choice := range marks.Choices {
		if mark, ok := selected[choice.MessageID]; ok {
			mark.Choice = choice.Option
			selected[choice.MessageID] = mark
		}
	}
	for id, link := range marks.Links {
		if mark, ok := selected[id]; ok {
			mark.Link = &link
			selected[id] = mark
		}
	}
	for id, update := range marks.Updates {
		if mark, ok := selected[id]; ok {
			mark.Updated = &update
			selected[id] = mark
		}
	}
	return selected
}

// marksBetween gives the marks changed by the events after one cursor, or from
// the start, up to and including another.
func marksBetween(marks sessionformat.ChatMarks, after, through *uint64) map[string]chatMark {
	return selectMarks(marks, func(_ string, changed uint64) bool {
		return through != nil && changed <= *through && (after == nil || changed > *after)
	})
}

// pageMarks gives the current marks of the messages in one page of history.
func pageMarks(marks sessionformat.ChatMarks, events []sessionformat.Event) map[string]chatMark {
	shown := make(map[string]bool)
	for _, event := range events {
		var row struct {
			ID      string
			Message struct{ ID string }
		}
		if (event.Type == "user/message" || event.Type == "assistant/message") && json.Unmarshal(event.Data, &row) == nil {
			shown[row.ID], shown[row.Message.ID] = true, true
		}
	}
	return selectMarks(marks, func(id string, _ uint64) bool { return shown[id] })
}

func historyMarks(value sessionformat.HistoryWindow) (sessionformat.ChatMarks, error) {
	var marks sessionformat.ChatMarks
	if raw := value.Views[sessionformat.ChatMarksView]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &marks); err != nil {
			return marks, err
		}
	}
	return marks, nil
}

// marksState is the data of chat.marks. It replaces the marks of the messages it
// names and says nothing about others.
func marksState(marks map[string]chatMark, through *uint64) map[string]any {
	return map[string]any{"marks": marks, "throughSeq": through}
}

// followedMarks gives the marks that one page of followed events has changed.
func followedMarks(worker NativeWorkerHTTPRuntime, page []sessionformat.Event, after, through *uint64) (map[string]chatMark, error) {
	if !slices.ContainsFunc(page, func(event sessionformat.Event) bool {
		return event.Type == sessionformat.ChatReactionEvent || event.Type == "user/message" || event.Type == "assistant/message"
	}) {
		return nil, nil
	}
	marks, err := worker.ChatMarks()
	if err != nil {
		return nil, err
	}
	return marksBetween(marks, after, through), nil
}

// liveReply takes Kami's reaction out of a reply that is still arriving and puts
// it on the owner's message at once. Its frames keep their places: text that may
// belong to the marker is sent empty, and follows as soon as it is clear.
type liveReply struct {
	worker NativeWorkerHTTPRuntime

	held    string // the start of the reply, while it may be a reaction
	decided bool
	settled bool // the block that starts the reply has arrived whole
	emoji   string

	placed bool
	asked  string // the message that shows the reaction before the reply is saved
}

func (l *liveReply) reset() { *l = liveReply{worker: l.worker} }

func (l *liveReply) text(text string) string {
	if l.decided {
		return text
	}
	l.held += text
	if sessionformat.MayBeReaction(l.held) {
		return ""
	}
	l.decided = true
	l.emoji, text = sessionformat.SplitReaction(l.held)
	return text
}

func (l *liveReply) chunk(chunk agent.ModelStreamChunk) agent.ModelStreamChunk {
	switch chunk["type"] {
	case "text-delta":
		text, _ := chunk["text"].(string)
		if shown := l.text(text); shown != text {
			// Every follower of the reply reads the same chunk.
			chunk = maps.Clone(chunk)
			chunk["text"] = shown
		}
	case "block-end":
		var block map[string]any
		switch value := chunk["block"].(type) {
		case agent.ModelStreamChunk:
			block = value
		case map[string]any:
			block = value
		}
		text, _ := block["text"].(string)
		if l.settled || block["type"] != "text" || strings.TrimSpace(text) == "" {
			return chunk
		}
		l.settled, l.decided = true, true
		if emoji, shown := sessionformat.SplitReaction(text); emoji != "" {
			l.emoji = emoji
			block = maps.Clone(block)
			block["text"] = shown
			chunk = maps.Clone(chunk)
			chunk["block"] = block
		}
	}
	return chunk
}

// place gives the marks of the message that Kami reacts to, once.
func (l *liveReply) place() (map[string]chatMark, error) {
	if l.emoji == "" || l.placed {
		return nil, nil
	}
	marks, err := l.worker.ChatMarks()
	if err != nil {
		return nil, err
	}
	l.placed, l.asked = true, marks.Asked
	if l.asked == "" {
		return nil, nil // Nobody wrote the message that this turn answers.
	}
	mark := selectMarks(marks, func(id string, _ uint64) bool { return id == l.asked })[l.asked]
	mark.Kami = l.emoji
	return map[string]chatMark{l.asked: mark}, nil
}

// forward projects one frame of the reply that is being followed. Marks that
// come with it are sent first.
func (l *liveReply) forward(frame agent.NativeAssistantStreamFrame) (agent.NativeAssistantStreamFrame, map[string]chatMark, error) {
	switch frame.Type {
	case "start":
		l.reset()
	case "chunk":
		frame.Chunk = l.chunk(frame.Chunk)
		marks, err := l.place()
		return frame, marks, err
	case "end":
		asked := l.asked
		l.reset()
		if asked == "" {
			return frame, nil, nil
		}
		// The reply is saved now, or was dropped and is written again. Either
		// way the saved marks are the right ones.
		marks, err := l.worker.ChatMarks()
		if err != nil {
			return frame, nil, err
		}
		saved := selectMarks(marks, func(id string, _ uint64) bool { return id == asked })
		return frame, map[string]chatMark{asked: saved[asked]}, nil
	}
	return frame, nil, nil
}

// baseline projects the part of a reply that has already arrived.
func (l *liveReply) baseline(baseline agent.NativeAssistantStreamBaseline) agent.NativeAssistantStreamBaseline {
	baseline = publicNativeAssistantBaseline(baseline, true)
	l.reset()
	if baseline.ActiveAttempt == nil {
		return baseline
	}
	for _, entry := range baseline.ActiveAttempt.Stream {
		record, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		switch record["type"] {
		case "text-chunks":
			if texts, ok := record["texts"].([]any); ok {
				for index, value := range texts {
					text, _ := value.(string)
					texts[index] = l.text(text)
				}
			}
		case "chunk":
			if chunk, ok := record["chunk"].(map[string]any); ok {
				record["chunk"] = map[string]any(l.chunk(agent.ModelStreamChunk(chunk)))
			}
		}
	}
	return baseline
}

func nativeWorkerReaction(c *gin.Context, worker NativeWorkerHTTPRuntime, options NativeWorkerHTTPOptions) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<10)
	var request struct {
		Emoji *string `json:"emoji"`
	}
	if c.ShouldBindJSON(&request) != nil || request.Emoji == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_reaction"})
		return
	}
	err := worker.React(c.Request.Context(), c.Param("messageId"), *request.Emoji)
	switch {
	case errors.Is(err, sessionformat.ErrInvalidReaction):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_reaction"})
	case errors.Is(err, sessionformat.ErrChatMessageNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "message_not_found"})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "reaction_failed"})
	default:
		if *request.Emoji != "" {
			reportReaction(c, worker, options)
		}
		c.Status(http.StatusNoContent)
	}
}
