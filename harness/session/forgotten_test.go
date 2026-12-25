package sessionformat

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/memory"
)

func forgottenPhrases(t *testing.T, phrases ...string) ForgottenPhrases {
	t.Helper()
	found, err := memory.NewPhrases(phrases)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func openForgotten(t *testing.T, path string) *ForgottenStore {
	t.Helper()
	store, err := OpenForgotten(path)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func surfaceText(surface Surface) string { return fmt.Sprintf("%s", surface.Messages) }

func TestForgottenIsCutFromMessagesToolsAndSummaries(t *testing.T) {
	events := []Event{
		surfaceEvent("user/message", 0, `{"id":"u1","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"I live at calle\n Lúna 3."}]}`, `"append"`, ""),
		surfaceEvent("assistant/message", 1, `{"turn":1,"step":1,"stream":[],"message":{"id":"a1","role":"assistant","source":{"kind":"model"},"providerReplay":{"content":[{"text":"Calle Lúna 3"}]},"content":[{"type":"text","text":"Saving it."},{"type":"tool-call","id":"c1","name":"memory","arguments":"{\"action\":\"save\",\"text\":\"Lives at Calle L\\u00fana 3\"}"},{"type":"tool-call","id":"c2","name":"time","arguments":"{\"zone\":\"UTC\"}"}]}}`, `"append"`, ""),
		surfaceEvent("tool/result", 2, `{"turn":1,"step":1,"meta":{"path":"calle lúna 3"},"message":{"id":"r1","role":"tool","source":{"kind":"tool","callId":"c1"},"toolCallId":"c1","content":[{"type":"text","text":"Saved: Calle Lúna 3"}]}}`, `"append"`, ""),
		surfaceEvent("tool/result", 3, `{"turn":1,"step":1,"message":{"id":"r2","role":"tool","source":{"kind":"tool","callId":"c2"},"toolCallId":"c2","content":[{"type":"text","text":"Noon"}]}}`, `"append"`, ""),
		surfaceEvent("user/message", 4, `{"id":"s1","role":"user","source":{"kind":"compact-checkpoint"},"content":[{"type":"text","text":"Checkpoint"},{"type":"text","text":"- Lives at Calle Lúna 3.\n- Likes tea."}]}`, `{"op":"replace","startSeq":0,"endSeq":3}`, `[[0,3]]`),
	}
	path := filepath.Join(t.TempDir(), "storages", "forgotten.json")
	store := openForgotten(t, path)
	read := func() ([]Event, error) { return events, nil }
	phrases := forgottenPhrases(t, "Calle Lúna 3")

	matches, err := store.Find("chat", read, phrases)
	if err != nil || len(matches) != 4 || store.Cuts("chat") != nil {
		t.Fatalf("preview = %+v, %v", matches, err)
	}
	for i, kind := range []string{ForgottenMessage, ForgottenToolCall, ForgottenToolResult, ForgottenSummary} {
		if matches[i].Kind != kind || !strings.Contains(strings.ToLower(matches[i].Text), "calle") {
			t.Fatalf("match %d = %+v, want a %s", i, matches[i], kind)
		}
	}
	if _, err := store.Forget("chat", read, phrases); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil || strings.Contains(strings.ToLower(string(saved)), "calle") {
		t.Fatalf("the file keeps the fact: %s, %v", saved, err)
	}

	store = openForgotten(t, path) // as after a restart
	cuts := store.Cuts("chat")
	shadowed, err := FoldModelSurface(events[:4], cuts)
	if err != nil {
		t.Fatal(err)
	}
	text := surfaceText(shadowed)
	for _, gone := range []string{"alle", `u00fa`, "providerReplay"} {
		if strings.Contains(text, gone) {
			t.Fatalf("the model still sees %q: %s", gone, text)
		}
	}
	for _, kept := range []string{ForgottenText, "Saving it.", `"id":"c1"`, `"toolCallId":"c1"`, `"arguments":"{}"`, "UTC", "Noon"} {
		if !strings.Contains(text, kept) {
			t.Fatalf("the model lost %q: %s", kept, text)
		}
	}
	if data := string(shadowed.ToolResultData[2]); strings.Contains(data, "lúna") || strings.Contains(data, "Lúna") {
		t.Fatalf("tool result data keeps the fact: %s", data)
	}
	current, err := FoldModelSurface(events, cuts)
	if text := surfaceText(current); err != nil || strings.Contains(text, "Calle") || !strings.Contains(text, "Likes tea.") {
		t.Fatalf("summary = %s, %v", text, err)
	}
	owner, err := FoldSurface(events[:4])
	if err != nil || !strings.Contains(surfaceText(owner), "Saved: Calle Lúna 3") {
		t.Fatalf("the owner lost their history: %+v, %v", owner, err)
	}
	if again, err := store.Find("chat", read, phrases); err != nil || len(again) != 0 {
		t.Fatalf("found again: %+v, %v", again, err)
	}
	// A second fact in the same summary leaves the first one out as well.
	if _, err := store.Forget("chat", read, forgottenPhrases(t, "tea")); err != nil {
		t.Fatal(err)
	}
	current, err = FoldModelSurface(events, store.Cuts("chat"))
	if text := surfaceText(current); err != nil || strings.Contains(text, "Calle") || strings.Contains(text, "tea") || !strings.Contains(text, "Checkpoint") {
		t.Fatalf("summary after two facts = %s, %v", text, err)
	}
}

func TestForgettingInAnOpenChatCoversTheRunningTurn(t *testing.T) {
	store := openForgotten(t, filepath.Join(t.TempDir(), "forgotten.json"))
	unread := func() ([]Event, error) { return nil, os.ErrInvalid } // an open chat is not read from disk
	c := newChatMarksChat(t)
	c.live.UseForgotten(store)
	c.exchange("u1", "I live at Calle Luna 3.", nil, "a1", "Noted.")
	c.start()
	c.input("u2", "user", "Forget my address.", nil)
	matches, err := store.Forget("chat", unread, forgottenPhrases(t, "Calle Luna 3"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("forget = %+v, %v", matches, err)
	}
	c.answer("a2", "I removed Calle Luna 3.") // written from the request of before
	c.end()
	c.exchange("u3", "What was this?", &MessageQuote{MessageID: "u1", Role: "user", Text: "I live at Calle Luna 3."}, "a3", "I do not know.")
	view := func() string {
		t.Helper()
		surface, err := c.live.ModelSurface()
		if err != nil {
			t.Fatal(err)
		}
		return surfaceText(surface) + c.context()
	}
	check := func() {
		t.Helper()
		var messages []json.RawMessage
		for _, event := range c.live.ModelEvents() {
			messages = append(messages, event.Data)
		}
		for _, event := range messages {
			var value struct{ Content, Message json.RawMessage }
			_ = json.Unmarshal(event, &value)
			if strings.Contains(string(value.Content)+string(value.Message), "Calle") {
				t.Fatalf("event keeps the fact: %s", event)
			}
		}
		// The quote stays in the stored message; what the model reads of it is the context.
		surface, err := c.live.ModelSurface()
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range surface.Messages {
			var message struct{ Content json.RawMessage }
			if json.Unmarshal(raw, &message) != nil || strings.Contains(string(message.Content), "Calle") {
				t.Fatalf("model sees %s", raw)
			}
		}
		if text := c.context(); !strings.Contains(text, ForgottenText) || strings.Contains(text, "Calle") {
			t.Fatalf("quote context = %q", text)
		}
	}
	check()
	c.restart()
	c.live.UseForgotten(store)
	check()
	owner, err := c.live.Surface()
	if err != nil || strings.Count(surfaceText(owner), "Calle Luna 3") < 2 {
		t.Fatalf("the owner lost their history: %v", err)
	}
	c.exchange("u4", "I moved back to Calle Luna 3.", nil, "a4", "Noted.")
	if !strings.Contains(view(), "moved back to Calle Luna 3") {
		t.Fatal("what the owner said later was cut too")
	}
}

func TestForgettingKeepsTheRestOfAQueuedMessage(t *testing.T) {
	store := openForgotten(t, filepath.Join(t.TempDir(), "forgotten.json"))
	c := newChatMarksChat(t)
	c.live.UseForgotten(store)
	message := map[string]any{"id": "u1", "role": "user", "source": map[string]any{"kind": "user"},
		"content": []any{map[string]any{"type": "text", "text": "Calle Luna 3 was my address. Is it raining?"}}}
	c.add("agent/inbox/spliced", map[string]any{"target": "next-turn", "start": 0, "inserted": []any{message}})
	matches, err := store.Forget("chat", nil, forgottenPhrases(t, "Calle Luna 3"))
	if err != nil || len(matches) != 1 || matches[0].Kind != ForgottenQueued {
		t.Fatalf("forget = %+v, %v", matches, err)
	}
	c.start()
	c.add("agent/inbox/spliced", map[string]any{"target": "next-turn", "start": 0, "removedCount": 1, "inserted": []any{}})
	c.add("user/message", message)
	surface, err := c.live.ModelSurface()
	if text := surfaceText(surface); err != nil || strings.Contains(text, "Calle") || !strings.Contains(text, "Is it raining?") {
		t.Fatalf("claimed message = %s, %v", text, err)
	}
	raw, _ := json.Marshal(message)
	if text := string(c.live.ModelMessage(raw)); strings.Contains(text, "Calle") || !strings.Contains(text, "raining") {
		t.Fatalf("message for recall = %s", text)
	}
}

func TestForkKeepsWhatWasForgotten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "forgotten.json")
	store := openForgotten(t, path)
	events := []Event{
		surfaceEvent("user/message", 0, `{"id":"u1","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"Calle Luna 3"}]}`, `"append"`, ""),
		surfaceEvent("user/message", 1, `{"id":"u2","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"Calle Luna 3 again"}]}`, `"append"`, ""),
	}
	if _, err := store.Forget("parent", func() ([]Event, error) { return events, nil }, forgottenPhrases(t, "Calle Luna 3")); err != nil {
		t.Fatal(err)
	}
	if err := store.Copy("parent", "child", 0); err != nil {
		t.Fatal(err)
	}
	cuts := openForgotten(t, path).Cuts("child")
	if cuts == nil || len(cuts.Seqs) != 1 || !cuts.Seqs[0].Message {
		t.Fatalf("child cuts = %+v", cuts)
	}
}
