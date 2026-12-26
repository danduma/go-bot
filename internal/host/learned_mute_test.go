package host

import (
	"context"

	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"kami/harness/clock"
	"kami/harness/memory"
	"kami/harness/recall"
	sessionformat "kami/harness/session"
	"kami/internal/hostruntime"
	"kami/internal/httpapi"
	"kami/internal/proactive"
)

// mutingModel answers with what the test prepared, and keeps the last request of the
// background Agent and of the chats.
type mutingModel struct {
	mu                     sync.Mutex
	background, chat       []any
	toldBackground, toChat string
}

func (m *mutingModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := string(raw)
	m.mu.Lock()
	defer m.mu.Unlock()
	answer := backgroundText("Noted.")
	switch {
	case strings.Contains(body, "Summarize the conversation ABOVE"):
	case strings.Contains(body, `"background_progress"`):
		m.toldBackground = body
		if m.background != nil {
			answer, m.background = m.background, nil
		}
	default:
		m.toChat = body
		if m.chat != nil {
			answer, m.chat = m.chat, nil
		}
	}
	backgroundResponse(w, answer)
}

func (m *mutingModel) told() (background, chat string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.toldBackground, m.toChat
}

// openMemoryDesk is openTopicDesk with the memory and the end of a turn as in the Host.
func openMemoryDesk(t *testing.T, root, main, model string) (*messageDesk, string) {
	t.Helper()
	d, topic := openTopicDesk(t, root, main, model)
	d.folder = memory.NewFolder(filepath.Join(root, "memory"))
	remember := func(runtime *hostruntime.NativeRuntime, id string) {
		runtime.Factory.Memory = d.folder
		runtime.Factory.RecallTurn = func(_ context.Context, id string, turn recall.Turn) recall.Turn {
			return recallPlace(d.folder, id, d.native.IsMainSession(id), nil, turn, d.topics)
		}
		runtime.TurnCommitted = func(events []sessionformat.Event) {
			d.b.observeTurn(events)
			slug, _ := d.topics.ChatTopic(id)
			d.b.observeLearningTurn(id, slug, events)
		}
	}
	open := d.native.Build
	d.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := open(id, resume)
		if err == nil {
			remember(runtime, id)
		}
		return runtime, err
	}
	build := d.b.build
	d.b.build = func(id, workspace, preset string) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, workspace, preset)
		if err == nil {
			remember(runtime, id)
		}
		return runtime, err
	}
	return d, topic.SessionID
}

// Three dismissed messages become a rule of their topic. The Agent that sends such messages
// belongs to no topic and has to follow it all the same, also after a restart, until the
// owner changes the rule.
func TestALearnedMuteReachesTheAgentThatSends(t *testing.T) {
	model := &mutingModel{}
	backend := httptest.NewServer(model)
	t.Cleanup(backend.Close)
	root, main := t.TempDir(), uuid.NewString()
	d, travel := openMemoryDesk(t, root, main, backend.URL)
	run := func(call []any) string {
		t.Helper()
		model.mu.Lock()
		model.background = call
		model.mu.Unlock()
		d.run(t, backgroundText("")) // The model above gives the call.
		d.arrived(t)
		background, _ := model.told()
		return background
	}
	ask := func(chat, text string, call []any) string {
		t.Helper()
		model.mu.Lock()
		model.chat = call
		model.mu.Unlock()
		runtime, err := d.native.Activate(t.Context(), chat, true)
		if err != nil {
			t.Fatal(err)
		}
		before := len(d.replies(t, chat))
		if _, err := runtime.SubmitText(t.Context(), text); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the chat has answered", func() bool {
			activity, err := runtime.Activity()
			return err == nil && activity.Idle && len(d.replies(t, chat)) > before
		})
		_, told := model.told()
		return told
	}

	server := httptest.NewServer(httpapi.NewNativeHostHTTP(d.native, httpapi.NativeWorkerHTTPOptions{OwnerOutcome: d.b.recordOwnerOutcome}))
	t.Cleanup(server.Close)
	for i, text := range []string{"Lisbon costs 90.", "Lisbon costs 85.", "Lisbon costs 88."} {
		run(backgroundCall("message_owner", ownerMessage(text, map[string]any{"topic": "travel", "important": false})))
		rows, err := d.b.learning.List(t.Context(), clock.Now())
		if err != nil || len(rows) != i+1 || rows[i].Topic != "travel" || rows[i].Outcome != "" {
			t.Fatalf("%+v %v", rows, err)
		}
		request, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, server.URL+"/v1/sessions/"+travel+"/messages/"+rows[i].Sources[0].ChatMessageID+"/outcome", strings.NewReader(`{"outcome":"dismissed"}`))
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			t.Fatal(response.Status)
		}
	}
	rows, err := d.b.learning.List(t.Context(), clock.Now())
	if err != nil || len(rows) != 3 || rows[2].Outcome != proactive.Dismissed {
		t.Fatalf("%+v %v", rows, err)
	}

	const rule = "[topics/travel/preferences.md]"
	told := run(backgroundCall("memory", map[string]any{"action": "save", "place": "topics/travel", "type": "Preference", "title": "Travel preferences",
		"body": "inferred: QUIET_FARES\n\nWhy: The last three were dismissed.\n\nHow to apply: Send no fare updates."}))
	if strings.Count(told, `\"outcome\":\"dismissed\"`) < 3 {
		t.Fatalf("the Agent was not shown what happened to its messages: %s", told)
	}
	if note, err := d.folder.Read("topics/travel/preferences.md"); err != nil || !strings.Contains(note.Body, "QUIET_FARES") {
		t.Fatalf("%+v %v", note, err)
	}

	d.close(t)
	d, travel = openMemoryDesk(t, root, main, backend.URL)
	d.runs = d.b.service.Snapshot().CompletedTurn
	d.turn(t, true)
	if told := run(nil); !strings.Contains(told, rule) {
		t.Fatal("after a restart the Agent that sends does not have the rule")
	}

	// The owner changes it. Nothing of this text is in the Agent's own history.
	note, err := d.folder.Read("topics/travel/preferences.md")
	if err != nil {
		t.Fatal(err)
	}
	note.Body = "RESUME_FARES\n\nWhy: The owner wants them back.\n\nHow to apply: Send fare updates."
	if _, _, err := d.folder.Save(t.Context(), note, memory.Source{By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if told := run(nil); !strings.Contains(told, "RESUME_FARES") {
		t.Fatal("the Agent that sends does not have the changed rule")
	}

	// A rule for everywhere, told in one chat, holds in the next. A topic's rule does not.
	told = ask(travel, "Always answer me in one line, everywhere.", backgroundCall("memory", map[string]any{"action": "save", "place": "me", "type": "Preference", "add": "ONE_LINE_ANSWERS"}))
	if !strings.Contains(told, "RESUME_FARES") {
		t.Fatal("the topic's own chat does not have its rule")
	}
	if told = ask(main, "What is on today?", nil); !strings.Contains(told, "ONE_LINE_ANSWERS") || strings.Contains(told, "RESUME_FARES") {
		t.Fatal("the main chat has the wrong rules")
	}
}
