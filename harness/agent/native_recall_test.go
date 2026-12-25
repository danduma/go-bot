package agent

import (
	"context"
	"encoding/json"
	"kami/harness/recall"
	sessionformat "kami/harness/session"
	"kami/internal/modeldata"
	"strings"
	"testing"
)

func TestRecallProjectionExpiresNotesAndKeepsToolPairs(t *testing.T) {
	raws := []string{
		`{"role":"user","source":{"kind":"runtime-context","form":"snapshot"},"content":[{"type":"text","text":"DELETED_PREFERENCE"}]}`,
		`{"role":"user","source":{"kind":"memory-recall","owner":"one"},"content":[{"type":"text","text":"CHOSEN_SECRET"}]}`,
		`{"id":"one","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"first"}]}`,
		`{"role":"assistant","content":[{"type":"tool-call","id":"read1","name":"memory","arguments":"{\"action\":\"read\",\"path\":\"people/anna.md\"}"}]}`,
		`{"role":"tool","toolCallId":"read1","source":{"kind":"memory-read","owner":"one"},"content":[{"type":"text","text":"READ_SECRET"}]}`,
		`{"id":"two","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"second"}]}`,
		`{"role":"user","source":{"kind":"runtime-context","form":"snapshot"},"content":[{"type":"text","text":"CURRENT_PREFERENCE"}]}`,
	}
	surface := sessionformat.Surface{}
	for i, raw := range raws {
		surface.Messages = append(surface.Messages, json.RawMessage(raw))
		surface.MessageSeqs = append(surface.MessageSeqs, uint64(i))
	}
	filtered := filterRecallSurface(surface, false)
	messages, err := nativeSurfaceModelMessages(filtered, func(string) string { return "memory" }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := json.Marshal(messages)
	for _, gone := range []string{"CHOSEN_SECRET", "READ_SECRET", "DELETED_PREFERENCE"} {
		if strings.Contains(string(text), gone) {
			t.Fatalf("expired memory leaked: %s", text)
		}
	}
	if !strings.Contains(string(text), "Memory read, removed after its turn") || !strings.Contains(string(text), "read1") {
		t.Fatalf("tool pair lost: %s", text)
	}
	if !strings.Contains(string(text), "CURRENT_PREFERENCE") {
		t.Fatal("current context lost")
	}
	summary := filterRecallSurface(surface, true)
	text, _ = json.Marshal(summary.Messages)
	if strings.Contains(string(text), "PREFERENCE") || strings.Contains(string(text), "SECRET") {
		t.Fatalf("summary absorbs memory: %s", text)
	}
}

type recallScoutModel struct{ t *testing.T }

func (m recallScoutModel) Complete(ctx context.Context, messages []Message, tools []ToolSpec) (modeldata.AssistantMessage, error) {
	route, ok := ModelRouteFromContext(ctx)
	if !ok || route.Provider != "chat-endpoint" || route.Model != "chat-model" || route.ReasoningEffort != "low" || len(tools) != 0 || ModelCallOptionsFromContext(ctx).Purpose != "recall" {
		m.t.Fatalf("wrong scout route/options: %+v", route)
	}
	if len(messages) != 2 || !strings.Contains(messages[0].Content, "would leaving this out") {
		m.t.Fatal("scout prompt missing")
	}
	return modeldata.AssistantMessage{Content: "```json\n" + `{"notes":[{"path":"people/anna.md","mode":"mention"}],"dates":[]}` + "\n```"}, nil
}
func TestScoutUsesChatEndpointAtLowEffort(t *testing.T) {
	live, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, ID: "scout", CreatedAt: 1}, &nativeTestJournal{})
	if err != nil {
		t.Fatal(err)
	}
	loop := &NativeLoop{session: live, model: recallScoutModel{t}, provider: "chat-endpoint", modelID: "chat-model", reasoningEffort: "high"}
	got, err := loop.ScoutRecall(t.Context(), recall.ScoutInput{Turn: recall.Turn{Message: "meeting"}})
	if err != nil || len(got.Notes) != 1 || got.Notes[0].Mode != "mention" {
		t.Fatalf("scout: %+v %v", got, err)
	}
	if loop.reasoningEffort != "high" {
		t.Fatal("scout changed the main effort")
	}
}

func TestCompactionRestoresSelectedNotesWithoutRecalling(t *testing.T) {
	live, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, ID: "compact-recall", CreatedAt: 1}, &nativeTestJournal{})
	if err != nil {
		t.Fatal(err)
	}
	model := &nativeCompactionModel{}
	loop, err := NewNativeLoop(live, model, "provider", "model", "prompt", nil, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	loop.SetRecall(func(context.Context, recall.Turn) (recall.Result, error) {
		calls++
		return recall.Result{Chosen: "SELECTED_FACT"}, nil
	}, "", "")
	owner, _ := json.Marshal(nativeTextMessage("owner", "user", map[string]any{"kind": "user"}, strings.Repeat("ordinary conversation ", 500)))
	if err = loop.prepareRecall(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	if _, err = loop.append("user/message", json.RawMessage(owner), json.RawMessage(`"append"`), nil); err != nil {
		t.Fatal(err)
	}
	if _, err = loop.append("user/message", nativeTextMessage("tail", "user", map[string]any{"kind": "runtime-context", "form": "snapshot"}, "Always context"), json.RawMessage(`"append"`), nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := loop.compactNativeOverflow(t.Context(), 0); err != nil || !ok {
		t.Fatalf("compact: %v %v", ok, err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		// A fresh loop reads the durable recall record, without choosing again.
		fresh, err := NewNativeLoop(live, model, "provider", "model", "prompt", nil, 2, 2)
		if err != nil {
			t.Fatal(err)
		}
		messages, err := fresh.modelMessages()
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(messages)
		if !strings.Contains(string(raw), "SELECTED_FACT") {
			t.Fatalf("compaction lost chosen note: %s", raw)
		}
	}
	if calls != 1 {
		t.Fatalf("recall ran %d times", calls)
	}
	next := nativeTextMessage("next-owner", "user", map[string]any{"kind": "user"}, "Continue")
	if _, err = loop.append("user/message", next, json.RawMessage(`"append"`), nil); err != nil {
		t.Fatal(err)
	}
	messages, err := loop.modelMessages()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(messages)
	if strings.Contains(string(raw), "SELECTED_FACT") {
		t.Fatal("restored note survived into next turn")
	}
}

func TestRecallTurnHasTheConversationAndTheOwnersTime(t *testing.T) {
	live, err := sessionformat.NewLiveSession(sessionformat.Header{Type: "session", Version: 4, ID: "recall-turn", CreatedAt: 1}, &nativeTestJournal{})
	if err != nil {
		t.Fatal(err)
	}
	loop, err := NewNativeLoop(live, &nativeCompactionModel{}, "provider", "model", "prompt", nil, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	var turn recall.Turn
	loop.SetRecall(func(_ context.Context, got recall.Turn) (recall.Result, error) {
		turn = got
		return recall.Result{}, nil
	}, "", "")
	say := func(id, kind, zone, text string) json.RawMessage {
		raw, _ := json.Marshal(nativeTextMessage(id, "user", map[string]any{"kind": kind, "clientTimeZone": zone}, text))
		return raw
	}
	for i := range 7 {
		add := func(kind string, data any, op json.RawMessage) {
			if _, err := loop.append(kind, data, op, nil); err != nil {
				t.Fatal(err)
			}
		}
		n := string(rune('0' + i))
		add("turn/start", map[string]any{"turn": i + 1}, nil)
		add("step/start", map[string]any{"turn": i + 1, "step": 1}, nil)
		add("user/message", say("m"+n, "user", "Asia/Tokyo", "question "+n), json.RawMessage(`"append"`))
		if _, err := loop.logAssistant(uint64(i+1), 1, modeldata.AssistantMessage{Content: "answer " + n}); err != nil {
			t.Fatal(err)
		}
		add("step/end", map[string]any{"turn": i + 1, "step": 1}, nil)
		add("turn/end", map[string]any{"turn": i + 1, "reason": map[string]any{"kind": "completed"}}, nil)
	}
	if err := loop.prepareRecall(t.Context(), say("now", "user", "", "And then?")); err != nil {
		t.Fatal(err)
	}
	if len(turn.History) != 5 || len(turn.Recent) != 10 || turn.Recent[0] != "Owner: question 2" || turn.Recent[9] != "Kami: answer 6" {
		t.Fatalf("conversation: %q %q", turn.History, turn.Recent)
	}
	if turn.Now.IsZero() || turn.Now.Location().String() != "Asia/Tokyo" {
		t.Fatalf("time: %v", turn.Now)
	}
}
