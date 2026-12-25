package host

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
	"kami/internal/modelsettings"
)

// signModel is a Responses endpoint that answers both the chat and the side
// call for its emoji.
type signModel struct {
	mu    sync.Mutex
	sign  func(w http.ResponseWriter, r *http.Request)
	chat  [][]any // one answer per call, then "Done."
	asked []map[string]any
}

func (m *signModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var request map[string]any
	_ = json.Unmarshal(body, &request)
	head, _, _ := strings.Cut(signSystem, "\n")
	m.mu.Lock()
	if bytes.Contains(body, []byte(head)) {
		m.asked = append(m.asked, request)
		sign := m.sign
		m.mu.Unlock()
		sign(w, r)
		return
	}
	answer := backgroundText("Done.")
	if len(m.chat) > 0 && !bytes.Contains(body, []byte("background_progress")) { // The background Agent asks too.
		answer, m.chat = m.chat[0], m.chat[1:]
	}
	m.mu.Unlock()
	backgroundResponse(w, answer)
}

func (m *signModel) requests() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.asked)
}

func signAnswer(text string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": backgroundText(text)})
	}
}

type signChat struct {
	t       *testing.T
	runtime *hostruntime.NativeRuntime
	events  <-chan hostruntime.HostEvent
	id      string
}

// newSignChat opens a real chat whose events go through the code under test.
func newSignChat(t *testing.T, model *signModel, queued ...json.RawMessage) *signChat {
	t.Helper()
	backend := httptest.NewServer(model)
	t.Cleanup(func() { backend.CloseClientConnections(); backend.Close() })
	fixture := newBackgroundFixture(t, t.TempDir(), uuid.NewString(), backend.URL, false)
	build := fixture.native.Build
	fixture.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err == nil {
			showSigns(runtime, fixture.native, fixture.models)
		}
		return runtime, err
	}
	events, stop := fixture.native.SubscribeHostEvents()
	t.Cleanup(stop)
	id := uuid.NewString()
	if len(queued) > 0 {
		// Persist input without starting a driver or a sign observer, as on a
		// Host that stopped after admission and before claiming the input.
		runtime, err := fixture.native.Build(id, false)
		if err != nil {
			t.Fatal(err)
		}
		live, err := runtime.Factory.Activate(t.Context(), runtime.Identity)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = live.Close() })
		for _, message := range queued {
			if _, err := live.Agent.AcceptMessage(t.Context(), message); err != nil {
				t.Fatal(err)
			}
		}
		if err := live.Close(); err != nil {
			t.Fatal(err)
		}
	}
	runtime, err := fixture.native.Activate(t.Context(), id, len(queued) > 0)
	if err != nil {
		t.Fatal(err)
	}
	return &signChat{t: t, runtime: runtime, events: events, id: id}
}

func (c *signChat) say(text string) string {
	c.t.Helper()
	id, err := c.runtime.SubmitText(c.t.Context(), text)
	if err != nil {
		c.t.Fatal(err)
	}
	return id
}

func (c *signChat) finished(id string) {
	c.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if _, ended, normal, err := c.runtime.MessageTurn(id); err != nil {
			c.t.Fatal(err)
		} else if ended {
			if !normal {
				c.t.Fatal("the reply failed")
			}
			return
		}
	}
	c.t.Fatal("no reply")
}

func (c *signChat) sign() chatSign {
	c.t.Helper()
	select {
	case event := <-c.events:
		sign, ok := event.Data.(chatSign)
		if !ok || event.Type != "chat.sign" || event.SessionID != c.id {
			c.t.Fatalf("%+v", event)
		}
		return sign
	case <-time.After(10 * time.Second):
		c.t.Fatal("no sign")
		return chatSign{}
	}
}

func (c *signChat) quiet(wait time.Duration) {
	c.t.Helper()
	select {
	case event := <-c.events:
		c.t.Fatalf("unexpected %+v", event)
	case <-time.After(wait):
	}
}

func TestAMessageGetsAnEmojiFromTheFastestModel(t *testing.T) {
	model := &signModel{sign: signAnswer("🍝")}
	chat := newSignChat(t, model)
	for _, text := range []string{"First question", "Second question", "Third question"} {
		id := chat.say(text)
		if sign := chat.sign(); sign != (chatSign{MessageID: id, Emoji: "🍝"}) {
			t.Fatalf("%+v", sign)
		}
		chat.finished(id)
	}
	id := chat.say("Where do I get good pasta?")
	chat.sign()
	chat.finished(id)

	requests := model.requests()
	if len(requests) != 4 {
		t.Fatalf("%d side calls", len(requests))
	}
	last := requests[3]
	if tools, ok := last["tools"].([]any); ok && len(tools) > 0 {
		t.Error("the side call has tools")
	}
	if last["reasoning"].(map[string]any)["effort"] != "low" {
		t.Error(last["reasoning"])
	}
	// The message and the last two turns, and nothing of the chat's own prompt.
	raw, _ := json.Marshal(last["input"])
	for text, want := range map[string]bool{"good pasta": true, "Third question": true, "Second question": true, "Done.": true, "First question": false} {
		if strings.Contains(string(raw), text) != want {
			t.Errorf("%q in the side call: %v", text, !want)
		}
	}
	// It is shown and gone: the chat's journal knows nothing of it.
	saved, err := chat.runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range saved {
		if strings.Contains(string(event.Data), "🍝") || strings.Contains(event.Type, "sign") {
			t.Errorf("saved: %s %s", event.Type, event.Data)
		}
	}
}

func TestAFailedOrOddAnswerLeavesTheDotsAndTheReply(t *testing.T) {
	for name, sign := range map[string]func(http.ResponseWriter, *http.Request){
		"refused":   func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusTooManyRequests) },
		"none":      signAnswer("none"),
		"two":       signAnswer("🍝🍝"),
		"words":     signAnswer("🍝 pasta"),
		"not on it": signAnswer("🖕"),
		"empty":     signAnswer(""),
	} {
		t.Run(name, func(t *testing.T) {
			chat := newSignChat(t, &signModel{sign: sign})
			chat.finished(chat.say("Where do I get good pasta?"))
			chat.quiet(200 * time.Millisecond)
		})
	}
}

func TestASlowEmojiIsDroppedAndHoldsNothingUp(t *testing.T) {
	gone := make(chan time.Duration, 1)
	chat := newSignChat(t, &signModel{sign: func(w http.ResponseWriter, r *http.Request) {
		began := time.Now()
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
		gone <- time.Since(began)
	}})
	chat.finished(chat.say("Where do I get good pasta?"))
	select {
	case <-gone:
		t.Fatal("the reply waited for the emoji")
	default:
	}
	select {
	case after := <-gone:
		if after > 5*time.Second {
			t.Fatalf("given up after %v", after)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the side call goes on")
	}
	chat.quiet(200 * time.Millisecond)
}

func TestAToolHasItsOwnEmojiWithoutAModel(t *testing.T) {
	chat := newSignChat(t, &signModel{
		sign: func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusInternalServerError) },
		chat: [][]any{backgroundCall("schedule_list", map[string]any{})},
	})
	id := chat.say("What did I plan?")
	sign := chat.sign()
	chat.finished(id)
	if sign.Emoji != "⏰" || sign.MessageID != "" || !hasToolCall(t, chat.runtime, sign.CallID) {
		t.Fatalf("%+v", sign)
	}
	chat.quiet(200 * time.Millisecond)
}

func TestASeriousMessageKeepsPlainDotsWhileToolsRun(t *testing.T) {
	model := &signModel{
		// Later than the tool, which must wait for the verdict and not the reply for either.
		sign: func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
			signAnswer("serious")(w, r)
		},
		chat: [][]any{backgroundCall("schedule_list", map[string]any{})},
	}
	chat := newSignChat(t, model)
	chat.finished(chat.say("My father died. What did I plan this week?"))
	chat.quiet(time.Second)

	// The next turn is judged by itself.
	model.mu.Lock()
	model.sign, model.chat = signAnswer("none"), [][]any{backgroundCall("schedule_list", map[string]any{})}
	model.mu.Unlock()
	id := chat.say("And what is for dinner?")
	if sign := chat.sign(); sign.CallID == "" || sign.Emoji != "⏰" {
		t.Fatalf("%+v", sign)
	}
	chat.finished(id)
}

func TestAResumedMessageIsJudgedWithoutHoldingUpTheReply(t *testing.T) {
	for _, verdict := range []string{"serious", "none"} {
		t.Run(verdict, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			model := &signModel{
				sign: func(w http.ResponseWriter, r *http.Request) {
					close(started)
					select {
					case <-release:
						signAnswer(verdict)(w, r)
					case <-r.Context().Done():
					}
				},
				chat: [][]any{backgroundCall("schedule_list", map[string]any{})},
			}
			const id = "restored-owner-message"
			chat := newSignChat(t, model, json.RawMessage(`{"id":"`+id+`","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"My father died. What did I plan this week?"}]}`))
			select {
			case <-started:
			case <-time.After(10 * time.Second):
				t.Fatal("the restored owner message was never classified")
			}
			chat.finished(id) // Classification is still blocked; the reply must finish.
			chat.quiet(20 * time.Millisecond)
			unblock()
			if verdict == "serious" {
				chat.quiet(200 * time.Millisecond)
			} else if sign := chat.sign(); sign.Emoji != "⏰" || !hasToolCall(t, chat.runtime, sign.CallID) {
				t.Fatalf("%+v", sign)
			}
			requests := model.requests()
			if len(requests) != 1 {
				t.Fatalf("%d classifications for one restored message", len(requests))
			}
			raw, _ := json.Marshal(requests[0]["input"])
			if !strings.Contains(string(raw), "My father died") {
				t.Fatal("classification did not receive the restored message")
			}
		})
	}
}

func hasToolCall(t *testing.T, runtime *hostruntime.NativeRuntime, id string) bool {
	t.Helper()
	events, err := runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(events, func(event sessionformat.Event) bool {
		var call struct{ CallID string }
		return event.Type == "tool/call" && json.Unmarshal(event.Data, &call) == nil && call.CallID == id
	})
}

func TestReadSign(t *testing.T) {
	for answer, want := range map[string]struct {
		emoji   string
		serious bool
	}{
		"🚆": {emoji: "🚆"}, " 🚆\n": {emoji: "🚆"},
		"✈": {emoji: "✈️"}, "✈️": {emoji: "✈️"}, // Models often leave out the invisible half.
		"serious": {serious: true}, "Serious.": {serious: true},
		"none": {}, "": {}, "🚆🚆": {}, "🚆 ok": {}, "🖕": {}, "not serious": {},
	} {
		if emoji, serious := readSign(answer); emoji != want.emoji || serious != want.serious {
			t.Errorf("%q: %q %v", answer, emoji, serious)
		}
	}
}

func TestToolSign(t *testing.T) {
	for _, c := range []struct{ name, arguments, want string }{
		{"connected_search", `{"source":"calendar","query":"mail"}`, "📅"},
		{"connected_search", `{"source":"mail"}`, "✉️"},
		{"connected_search", `{"query":"calendar"}`, "🔎"},
		{"connected_search", ``, "🔎"},
		{"connected_api", `{"url":"https://www.googleapis.com/calendar/v3/calendars/primary/events?q=gmail"}`, "📅"},
		{"connected_api", `{"url":"https://gmail.googleapis.com/gmail/v1/users/me/messages"}`, "✉️"},
		{"connected_api", `{"url":"https://api.example.com/v1"}`, "🔗"},
		{"mcp__google_calendar__list_events", `{}`, "📅"},
		{"mcp__spotify__play", `{}`, "🎵"},
		{"mcp__unknown__thing", `{}`, ""},
		{"web_search", `{}`, "🔎"},
		{"ask_user_question", `{}`, ""},
	} {
		if got := toolSign(c.name, c.arguments); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.name, c.arguments, got, c.want)
		}
	}
}

func TestFastestModel(t *testing.T) {
	for _, c := range []struct {
		models    []string
		own, want string
	}{
		{[]string{"claude-opus-5-6", "claude-haiku-5-5", "claude-sonnet-5-6"}, "claude-opus-5-6", "claude-haiku-5-5"},
		{[]string{"big", "big-mini", "big-nano"}, "big", "big-nano"},
		{[]string{"gemini-pro", "gemini-flash"}, "gemini-pro", "gemini-flash"}, // "gemini" is not a mini.
		{[]string{"a-flash", "b-flash"}, "b-flash", "b-flash"},
		{[]string{"first", "second"}, "second", "second"},
	} {
		if got := fastestModel(modelsettings.Endpoint{Models: c.models}, c.own); got != c.want {
			t.Errorf("%v: %q, want %q", c.models, got, c.want)
		}
	}
}
