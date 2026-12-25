package sessionformat

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// chatMarksChat drives a file-backed Session through the lifecycle of a real
// chat, so that a restart reads and checks what was written.
type chatMarksChat struct {
	t     *testing.T
	store FileStore
	live  *LiveSession
	turn  int
	step  int
}

func newChatMarksChat(t *testing.T) *chatMarksChat {
	t.Helper()
	store := FileStore{Root: filepath.Join(t.TempDir(), "sessions"), ProjectCWD: "/workspace/chat", Claim: v4Claim}
	header := v4TestHeader("chat")
	header.CWD = store.ProjectCWD
	journal, err := store.Create(t.Context(), header)
	if err != nil {
		t.Fatal(err)
	}
	live, err := NewLiveSession(header, journal)
	if err != nil {
		t.Fatal(err)
	}
	c := &chatMarksChat{t: t, store: store, live: live}
	t.Cleanup(func() { _ = c.live.Close() })
	return c
}

func (c *chatMarksChat) add(kind string, data any) {
	c.t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		c.t.Fatal(err)
	}
	input := EventInput{Type: kind, Data: raw}
	if surfaceEligible(kind) {
		input.SurfaceOp = json.RawMessage(`"append"`)
	}
	if _, err := c.live.Append(input); err != nil {
		c.t.Fatal(err)
	}
}

func (c *chatMarksChat) start() {
	c.t.Helper()
	c.turn, c.step = c.turn+1, 0
	c.add("turn/start", map[string]any{"turn": c.turn})
	c.nextStep()
}

func (c *chatMarksChat) nextStep() {
	c.t.Helper()
	if c.step > 0 {
		c.add("step/end", map[string]any{"turn": c.turn, "step": c.step})
	}
	c.step++
	c.add("step/start", map[string]any{"turn": c.turn, "step": c.step})
}

func (c *chatMarksChat) end() {
	c.t.Helper()
	c.add("step/end", map[string]any{"turn": c.turn, "step": c.step})
	c.add("turn/end", map[string]any{"turn": c.turn, "reason": map[string]any{"kind": "completed"}})
}

func (c *chatMarksChat) input(id, kind, text string, quote *MessageQuote) {
	c.t.Helper()
	source := map[string]any{"kind": kind}
	if quote != nil {
		source["replyTo"] = quote
	}
	c.add("user/message", map[string]any{"id": id, "role": "user", "source": source, "content": []any{map[string]any{"type": "text", "text": text}}})
}

func (c *chatMarksChat) answer(id, text string) {
	c.t.Helper()
	c.add("assistant/message", map[string]any{"turn": c.turn, "step": c.step, "stream": []any{}, "message": map[string]any{
		"id": id, "role": "assistant", "source": map[string]any{"kind": "model", "provider": "test", "model": "test"},
		"content": []any{map[string]any{"type": "text", "text": text}}}})
}

func (c *chatMarksChat) exchange(userID, text string, quote *MessageQuote, answerID, answer string) {
	c.t.Helper()
	c.start()
	c.input(userID, "user", text, quote)
	c.answer(answerID, answer)
	c.end()
}

func (c *chatMarksChat) restart() {
	c.t.Helper()
	if err := c.live.Close(); err != nil {
		c.t.Fatal(err)
	}
	journal, artifact, err := c.store.Open(c.t.Context(), "chat")
	if err != nil {
		c.t.Fatal(err)
	}
	live, err := RestoreLiveSession(artifact, journal)
	if err != nil {
		c.t.Fatal(err)
	}
	c.live = live
}

func (c *chatMarksChat) marks() ChatMarks {
	c.t.Helper()
	marks, err := c.live.ChatMarks(LiveCut)
	if err != nil {
		c.t.Fatal(err)
	}
	return marks
}

// seen gives the marks without their times, which come from the clock.
func (c *chatMarksChat) seen() (reactions, choices []string) {
	c.t.Helper()
	marks := c.marks()
	for _, r := range marks.Reactions {
		reactions = append(reactions, fmt.Sprintf("%s %s %s", r.By, r.Emoji, r.MessageID))
	}
	for _, choice := range marks.Choices {
		choices = append(choices, choice.MessageID+" "+choice.Option)
	}
	return reactions, choices
}

func (c *chatMarksChat) context() string {
	c.t.Helper()
	raw, err := c.live.ChatContextMessage("context")
	if err != nil {
		c.t.Fatal(err)
	}
	if raw == nil {
		return ""
	}
	var message struct{ Content []struct{ Text string } }
	if err := json.Unmarshal(raw, &message); err != nil || len(message.Content) != 1 {
		c.t.Fatalf("bad context message %s: %v", raw, err)
	}
	return message.Content[0].Text
}

func TestReactionsQuotesAndChoicesSurviveARestart(t *testing.T) {
	c := newChatMarksChat(t)
	c.exchange("u1", "I passed!", nil, "a1", "[[react:🎉]]\nWell done! How do we celebrate?\n```replies\nDinner\nA trip\n```")
	if err := c.live.React("a1", "❤️"); err != nil {
		t.Fatal(err)
	}
	quote, err := c.live.QuoteMessage("a1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (MessageQuote{MessageID: "a1", Role: "assistant", Text: "Well done! How do we celebrate?"}); quote != want {
		t.Fatalf("quote = %#v, want %#v", quote, want)
	}
	c.exchange("u2", "A trip", &quote, "a2", "Where to?")
	before := c.marks()
	note := c.context()

	c.restart()
	reactions, choices := c.seen()
	if want := []string{"kami 🎉 u1", "user ❤️ a1"}; !reflect.DeepEqual(reactions, want) {
		t.Fatalf("reactions = %q, want %q", reactions, want)
	}
	if want := []string{"a1 A trip"}; !reflect.DeepEqual(choices, want) {
		t.Fatalf("choices = %q, want %q", choices, want)
	}
	if after := c.marks(); !reflect.DeepEqual(before, after) {
		t.Fatalf("restart changed %#v into %#v", before, after)
	}
	if after := c.context(); note == "" || after != note {
		t.Fatalf("restart changed the note to the model from %q to %q", note, after)
	}

	// A closed chat is read from its file, and shows the same.
	if err := c.live.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	window, err := (&FileHistoryReader{}).Read(t.Context(), c.store, "chat", HistoryRequest{Kind: HistoryState})
	if err != nil {
		t.Fatal(err)
	}
	var stored ChatMarks
	if err := json.Unmarshal(window.Views[ChatMarksView], &stored); err != nil || !reflect.DeepEqual(stored, before) {
		t.Fatalf("stored view = %#v, %v; want %#v", stored, err, before)
	}
}

func TestReactionAnswerIsSavedWithoutFollowUpText(t *testing.T) {
	c := newChatMarksChat(t)
	c.exchange("u1", "I passed!", nil, "a1", "How do we celebrate?")
	if err := c.live.React("a1", "❤️"); err != nil {
		t.Fatal(err)
	}
	c.restart()
	// MEM 7 can read the answer directly from the journal, even if the
	// owner never sends more text and no chat-context note is written.
	events := c.live.Events()
	if marker := events[len(events)-1]; marker.Type != "session/end-seed" {
		t.Fatalf("the restart ended with %+v", marker)
	}
	last := events[len(events)-2] // The restart adds its marker after it.
	if last.Type != ChatReactionEvent || !last.Ignorable {
		t.Fatalf("last saved event = %+v", last)
	}
	var answer ChatReaction
	if err := json.Unmarshal(last.Data, &answer); err != nil {
		t.Fatal(err)
	}
	if want := (ChatReaction{MessageID: "a1", Emoji: "❤️", Text: "How do we celebrate?"}); answer != want {
		t.Fatalf("saved answer = %+v, want %+v", answer, want)
	}
}

func TestReactionCanBeChangedAndTakenBack(t *testing.T) {
	c := newChatMarksChat(t)
	c.exchange("u1", "Hi", nil, "a1", "Hello")
	count := func() int { return len(c.live.Events()) }
	start := count()
	for _, emoji := range []string{"👍", "👍", "😂"} {
		if err := c.live.React("a1", emoji); err != nil {
			t.Fatal(err)
		}
	}
	if count() != start+2 {
		t.Fatalf("a repeated reaction was stored again: %d events", count()-start)
	}
	if reactions, _ := c.seen(); !reflect.DeepEqual(reactions, []string{"user 😂 a1"}) {
		t.Fatalf("reactions = %q", reactions)
	}
	if err := c.live.React("a1", ""); err != nil {
		t.Fatal(err)
	}
	if reactions, _ := c.seen(); len(reactions) != 0 {
		t.Fatalf("reaction stayed: %q", reactions)
	}
	if note := c.context(); note != "" {
		t.Fatalf("the model hears of a reaction it never saw: %q", note)
	}
	// A client that was away learns that the reaction is gone.
	if marks := c.marks(); marks.Changed["a1"] != c.live.Events()[count()-1].Seq {
		t.Fatalf("changed = %v", marks.Changed)
	}
	folded, err := FoldChatMarks(c.live.Events())
	if err != nil || !reflect.DeepEqual(folded, c.marks()) {
		t.Fatalf("folded = %#v, %v; want %#v", folded, err, c.marks())
	}
	stored := count()
	if err := c.live.React("a1", "great"); !errors.Is(err, ErrInvalidReaction) {
		t.Fatalf("a word was accepted: %v", err)
	}
	for _, id := range []string{"missing", "", "u1"} {
		if err := c.live.React(id, "👍"); !errors.Is(err, ErrChatMessageNotFound) {
			t.Fatalf("reaction to %q = %v", id, err)
		}
	}
	if count() != stored {
		t.Fatal("a refused reaction was stored")
	}
}

func TestReactionStartsNoTurnAndStaysOutOfTheConversation(t *testing.T) {
	c := newChatMarksChat(t)
	c.exchange("u1", "Hi", nil, "a1", "Hello")
	before, err := c.live.ModelSurface()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.live.React("a1", "👍"); err != nil {
		t.Fatal(err)
	}
	after, err := c.live.ModelSurface()
	if err != nil || !reflect.DeepEqual(before.Messages, after.Messages) {
		t.Fatalf("a reaction entered the conversation: %v", err)
	}
	if err := c.live.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !c.live.DurableActivity().Idle {
		t.Fatal("a reaction made the Session busy")
	}
}

func TestModelHearsOfEachReactionAndQuoteOnce(t *testing.T) {
	c := newChatMarksChat(t)
	c.exchange("u1", "Train or plane?", nil, "a1", "[[react:🚆]]\nThe night train.")
	if note := c.context(); note != "" {
		t.Fatalf("Kami's own reaction was reported to it: %q", note)
	}
	if err := c.live.React("a1", "👍"); err != nil {
		t.Fatal(err)
	}
	quote, err := c.live.QuoteMessage("a1")
	if err != nil {
		t.Fatal(err)
	}
	c.start()
	c.input("u2", "user", "How long does it take?", &quote)
	note := c.context()
	for _, want := range []string{"👍", "The night train.", "How long does it take?"} {
		if !strings.Contains(note, want) {
			t.Fatalf("%q is missing from %q", want, note)
		}
	}
	if strings.Contains(note, "react:") {
		t.Fatalf("a marker reached the note: %q", note)
	}

	// The owner changes the reaction after the note was written and before it
	// is stored. The note must not swallow that change.
	raw, err := c.live.ChatContextMessage("context-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.live.React("a1", ""); err != nil {
		t.Fatal(err)
	}
	c.add("user/message", raw)
	note = c.context()
	if !strings.Contains(note, "took back") || strings.Contains(note, "How long") {
		t.Fatalf("second note = %q", note)
	}
	raw, err = c.live.ChatContextMessage("context-2")
	if err != nil {
		t.Fatal(err)
	}
	c.add("user/message", raw)
	c.answer("a2", "Ten hours.")
	c.end()
	if note = c.context(); note != "" {
		t.Fatalf("told again: %q", note)
	}
	c.restart()
	if note = c.context(); note != "" {
		t.Fatalf("told again after a restart: %q", note)
	}
}

// Clients draw all steps of one answer as one bubble, named after its first
// visible step.
func TestMarksBelongToTheBubbleTheOwnerSees(t *testing.T) {
	c := newChatMarksChat(t)
	c.start()
	c.input("u1", "user", "Plan it", nil)
	c.answer("a1", "Let me look.")
	c.nextStep()
	c.answer("a2", "Train or plane?\n```replies\nTrain\nPlane\n```")
	// A message sent while Kami works splits the answer into two bubbles.
	c.nextStep()
	c.input("u2", "user", "Plane", nil)
	c.answer("a3", "[[react:✈️]]\nBooked.")
	c.end()
	if err := c.live.React("a2", "👍"); err != nil {
		t.Fatal(err)
	}
	reactions, choices := c.seen()
	if want := []string{"kami ✈️ u2", "user 👍 a1"}; !reflect.DeepEqual(reactions, want) {
		t.Fatalf("reactions = %q, want %q", reactions, want)
	}
	if want := []string{"a1 Plane"}; !reflect.DeepEqual(choices, want) {
		t.Fatalf("choices = %q, want %q", choices, want)
	}
	for id, want := range map[string]string{"a1": "Train or plane?", "a2": "Train or plane?", "a3": "Booked."} {
		if quote, err := c.live.QuoteMessage(id); err != nil || quote.Text != want {
			t.Fatalf("quote of %s = %#v, %v", id, quote, err)
		}
	}
	if quote, err := c.live.QuoteMessage("u1"); err != nil || quote != (MessageQuote{MessageID: "u1", Role: "user", Text: "Plan it"}) {
		t.Fatalf("quote of the owner = %#v, %v", quote, err)
	}
}

func TestChoiceNeedsAnOfferedAnswer(t *testing.T) {
	c := newChatMarksChat(t)
	c.exchange("u1", "Dinner?", nil, "a1", "Where?\n```replies\nItalian\nThai\n```")
	c.exchange("u2", "Something else", nil, "a2", "Such as?")
	c.exchange("u3", "Thai", nil, "a3", "Fine.")
	if _, choices := c.seen(); len(choices) != 0 {
		t.Fatalf("a later message chose an old answer: %q", choices)
	}
	quote, err := c.live.QuoteMessage("a1")
	if err != nil {
		t.Fatal(err)
	}
	c.exchange("u4", "Thai", &quote, "a4", "Thai it is.")
	c.exchange("u5", "Italian", &quote, "a5", "Italian then.")
	if _, choices := c.seen(); !reflect.DeepEqual(choices, []string{"a1 Italian"}) {
		t.Fatalf("choices = %q", choices)
	}
}

func TestReactionInAScheduledTurnHasNoMessageToSitOn(t *testing.T) {
	c := newChatMarksChat(t)
	c.exchange("u1", "Remind me tomorrow", nil, "a1", "I will.")
	c.start()
	c.input("s1", "schedule", "Remind the user", nil)
	c.answer("a2", "[[react:⏰]]\nTime to go!")
	c.end()
	if reactions, _ := c.seen(); len(reactions) != 0 {
		t.Fatalf("reactions = %q", reactions)
	}
}

func TestLongQuoteIsShortened(t *testing.T) {
	c := newChatMarksChat(t)
	c.exchange("u1", "Tell me", nil, "a1", strings.Repeat("é", maxQuoteRunes+1))
	quote, err := c.live.QuoteMessage("a1")
	if err != nil || quote.Text != strings.Repeat("é", maxQuoteRunes)+"…" {
		t.Fatalf("quote = %d bytes, %v", len(quote.Text), err)
	}
}

func TestRepliesAreWhatTheOwnerCanRead(t *testing.T) {
	c := newChatMarksChat(t)
	last := func() uint64 { return uint64(len(c.live.Events()) - 1) }
	var want []uint64
	c.start()
	c.input("u1", "user", "Where to?", nil)
	c.answer("a1", "Let me look.")
	c.nextStep()
	c.answer("a2", "Lisbon.") // The same bubble goes on.
	want = append(want, last())
	c.end()
	c.exchange("u2", "Thanks", nil, "a3", "[[react:🎉]]") // Nothing to read.
	c.start()
	c.input("s1", "schedule", "Reminder", nil)
	c.answer("a4", "Your flight is at nine.")
	want = append(want, last())
	c.end()
	for range 2 {
		if got := c.marks(); !reflect.DeepEqual(got.Replies, want) || got.LastMessageAt == 0 {
			t.Fatalf("%+v, want %v", got, want)
		}
		c.restart()
	}
}
