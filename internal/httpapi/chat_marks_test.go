package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/harness/agent"
	"kami/harness/assembly"
	"kami/harness/session"
	"kami/internal/executor"
	"kami/internal/hostruntime"
	"kami/internal/modeldata"
)

// marksModel gives its replies in order and keeps what it was sent.
type marksModel struct {
	mu      sync.Mutex
	replies []string
	seen    []string
}

func (m *marksModel) Complete(_ context.Context, messages []agent.Message, _ []agent.ToolSpec) (modeldata.AssistantMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []string
	for _, message := range messages {
		all = append(all, message.Content)
	}
	m.seen = append(m.seen, strings.Join(all, "\n"))
	if len(m.replies) == 0 {
		return modeldata.AssistantMessage{}, fmt.Errorf("unexpected model call %d", len(m.seen))
	}
	reply := m.replies[0]
	m.replies = m.replies[1:]
	return modeldata.AssistantMessage{Content: reply}, nil
}

func (m *marksModel) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.seen...)
}

func TestReactionsQuotesAndChoicesOverHTTPSurviveARestart(t *testing.T) {
	root := t.TempDir()
	model := &marksModel{replies: []string{"[[react:🎉]]\nWell done! How do we celebrate?\n```replies\nDinner\nA trip\n```", "Where to?"}}
	store := sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: func(context.Context, string) (func(), error) { return func() {}, nil }}
	host := &hostruntime.NativeHost{UserID: "marks", Mode: "docker"}
	host.Build = func(id string, _ bool) (*hostruntime.NativeRuntime, error) {
		return &hostruntime.NativeRuntime{
			Factory:  assembly.NativeFactory{Storage: executor.NativeFileStorage{Store: store, SessionID: id}, Builder: titleHTTPBuilder{root}, Model: model, Provider: "p", ModelID: "m", SystemPrompt: "Help.", Limits: agent.Limits{MaxSteps: 2, MaxToolCalls: 2}},
			Identity: assembly.NativeRuntimeIdentity{UserID: host.UserID, SessionID: id, Workspace: root},
		}, nil
	}
	defer host.Close(context.Background())
	reader := &sessionformat.FileHistoryReader{}
	host.ReadHistory = func(ctx context.Context, id string, q sessionformat.HistoryRequest) (sessionformat.HistoryWindow, error) {
		return reader.Read(ctx, store, id, q)
	}
	id, first, second := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := host.Activate(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	var outcomeMu sync.Mutex
	var outcomes []string
	var outcomeErr error
	server := httptest.NewServer(NewNativeHostHTTP(host, NativeWorkerHTTPOptions{OwnerOutcome: func(_ context.Context, sessionID, messageID, outcome string) error {
		outcomeMu.Lock()
		defer outcomeMu.Unlock()
		outcomes = append(outcomes, sessionID+" "+messageID+" "+outcome)
		return outcomeErr
	}}))
	defer server.Close()
	reported := func(want ...string) {
		t.Helper()
		outcomeMu.Lock()
		defer outcomeMu.Unlock()
		if !reflect.DeepEqual(outcomes, want) {
			t.Fatalf("outcomes = %q, want %q", outcomes, want)
		}
		outcomes = nil
	}
	call := func(method, path string, body any, want int) {
		t.Helper()
		data, _ := json.Marshal(body)
		request, _ := http.NewRequestWithContext(t.Context(), method, server.URL+"/v1/sessions/"+id+path, strings.NewReader(string(data)))
		request.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("%s %s %s = %d, want %d", method, path, data, response.StatusCode, want)
		}
	}
	type page struct {
		Events []struct {
			Type string
			Data struct {
				chatMessage
				Message chatMessage
			}
		}
		ThroughSeq *uint64
		Marks      map[string]chatMark
	}
	transcript := func(turns int) page {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
			response, err := server.Client().Get(server.URL + "/v1/sessions/" + id + "/transcript")
			if err != nil {
				t.Fatal(err)
			}
			var value page
			err = json.NewDecoder(response.Body).Decode(&value)
			response.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			ended := 0
			for _, event := range value.Events {
				if event.Type == "turn/end" {
					ended++
				}
			}
			if ended == turns {
				return value
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d turns ended, want %d", ended, turns)
			}
		}
	}

	call(http.MethodPost, "/messages?id="+first, map[string]string{"content": "I passed!"}, http.StatusAccepted)
	opened := transcript(1)
	var answer chatMessage
	for _, event := range opened.Events {
		if event.Type == "assistant/message" {
			answer = event.Data.Message
		}
	}
	if len(answer.Blocks) != 1 || answer.Blocks[0].Text != "Well done! How do we celebrate?\n```replies\nDinner\nA trip\n```" {
		t.Fatalf("answer = %+v", answer)
	}
	if want := map[string]chatMark{first: {Kami: "🎉"}}; !reflect.DeepEqual(opened.Marks, want) {
		t.Fatalf("marks = %v, want %v", opened.Marks, want)
	}

	// The chat is not running. A reaction opens it, and starts no turn.
	if err := host.StopSession(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	// Reading the chat reports nothing by itself. What a device saw is taken
	// without opening the chat.
	reported()
	outcome := "/messages/" + answer.ID + "/outcome"
	call(http.MethodPut, outcome, map[string]string{"outcome": "opened"}, http.StatusNoContent)
	call(http.MethodPut, outcome, map[string]string{"outcome": "dismissed"}, http.StatusNoContent)
	for _, wrong := range []string{"answered", "ignored", ""} {
		call(http.MethodPut, outcome, map[string]string{"outcome": wrong}, http.StatusBadRequest)
	}
	reported(id+" "+answer.ID+" opened", id+" "+answer.ID+" dismissed")
	if _, live := host.Session(id); live {
		t.Fatal("an outcome opened the chat")
	}
	outcomeMu.Lock()
	outcomeErr = errors.New("disk full")
	outcomeMu.Unlock()
	call(http.MethodPut, outcome, map[string]string{"outcome": "opened"}, http.StatusServiceUnavailable)
	reported(id + " " + answer.ID + " opened")
	reaction := "/messages/" + answer.ID + "/reaction"
	call(http.MethodPut, reaction, map[string]string{"emoji": "❤️"}, http.StatusNoContent)
	reported(id + " " + answer.ID + " answered") // The reaction is saved, though the outcome was not.
	outcomeMu.Lock()
	outcomeErr = nil
	outcomeMu.Unlock()
	call(http.MethodPut, reaction, map[string]string{"emoji": ""}, http.StatusNoContent)
	reported() // Taking a reaction back is no answer.
	call(http.MethodPut, reaction, map[string]string{"emoji": "❤️"}, http.StatusNoContent)
	reported(id + " " + answer.ID + " answered")
	call(http.MethodPut, reaction, map[string]string{"emoji": "great"}, http.StatusBadRequest)
	call(http.MethodPut, reaction, map[string]string{}, http.StatusBadRequest)
	call(http.MethodPut, "/messages/"+first+"/reaction", map[string]string{"emoji": "❤️"}, http.StatusNotFound)
	reported()
	transcript(1)
	if calls := len(model.requests()); calls != 1 {
		t.Fatalf("the reaction called the model: %d calls", calls)
	}

	call(http.MethodPost, "/messages?replyTo=missing", map[string]string{"content": "A trip"}, http.StatusBadRequest)
	call(http.MethodPost, "/messages?id="+second+"&replyTo="+answer.ID, map[string]string{"content": "A trip"}, http.StatusAccepted)
	transcript(2)
	request := model.requests()[1]
	for _, want := range []string{"reacted with ❤️", `"A trip" replies to your earlier message: "Well done! How do we celebrate?"`} {
		if !strings.Contains(request, want) {
			t.Fatalf("%q is missing from what the model saw:\n%s", want, request)
		}
	}

	if err := host.StopSession(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	closed := transcript(2)
	want := map[string]chatMark{first: {Kami: "🎉"}, answer.ID: {User: "❤️", Choice: "A trip"}}
	if !reflect.DeepEqual(closed.Marks, want) {
		t.Fatalf("marks after a restart = %v, want %v", closed.Marks, want)
	}
	quoted := false
	for _, event := range closed.Events {
		if event.Type == "user/message" && event.Data.ID == second {
			quoted = event.Data.ReplyTo != nil && *event.Data.ReplyTo == sessionformat.MessageQuote{MessageID: answer.ID, Role: "assistant", Text: "Well done! How do we celebrate?"}
		}
	}
	if !quoted {
		t.Fatal("the quote is gone after a restart")
	}

	// A client that was away since the first answer gets only what changed.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	stream, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/v1/host/stream?cursors=%%7B%%22%s%%22%%3A%d%%7D", server.URL, id, *opened.ThroughSeq), nil)
	response, err := server.Client().Do(stream)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	for scanner := bufio.NewScanner(response.Body); ; {
		if !scanner.Scan() {
			t.Fatal("no chat.marks on the Host stream", scanner.Err())
		}
		var event struct {
			SessionID, Type string
			Data            struct{ Marks map[string]chatMark }
		}
		data, found := strings.CutPrefix(scanner.Text(), "data: ")
		if !found || json.Unmarshal([]byte(data), &event) != nil || event.Type != "chat.marks" {
			continue
		}
		if want := map[string]chatMark{answer.ID: {User: "❤️", Choice: "A trip"}}; event.SessionID != id || !reflect.DeepEqual(event.Data.Marks, want) {
			t.Fatalf("marks after the cursor = %v, want %v", event.Data.Marks, want)
		}
		return
	}
}

func TestMarksAfterACursorIncludeAReactionTakenBack(t *testing.T) {
	marks := sessionformat.ChatMarks{
		Reactions: []sessionformat.MessageReaction{{MessageID: "old", By: sessionformat.ReactionByUser, Emoji: "👍"}, {MessageID: "new", By: sessionformat.ReactionByKami, Emoji: "🎉"}},
		Changed:   map[string]uint64{"old": 3, "gone": 7, "new": 8, "later": 12},
	}
	after, through := uint64(3), uint64(8)
	if got, want := marksBetween(marks, &after, &through), (map[string]chatMark{"gone": {}, "new": {Kami: "🎉"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := marksBetween(marks, nil, nil); len(got) != 0 {
		t.Fatalf("an empty chat has marks: %v", got)
	}
}

func liveReplyWorker(source string) *nativeHTTPWorker {
	return &nativeHTTPWorker{events: []sessionformat.Event{
		{Seq: 0, Type: "turn/start", Data: json.RawMessage(`{"turn":1}`)},
		{Seq: 1, Type: "user/message", Data: json.RawMessage(`{"id":"asked","role":"user","source":{"kind":"` + source + `"},"content":[{"type":"text","text":"I passed!"}]}`)},
	}}
}

func TestLiveReplyHidesTheReactionAndPlacesItAtOnce(t *testing.T) {
	reply := liveReply{worker: liveReplyWorker("user")}
	send := func(frame agent.NativeAssistantStreamFrame) (string, map[string]chatMark) {
		t.Helper()
		frame, marks, err := reply.forward(frame)
		if err != nil {
			t.Fatal(err)
		}
		text, _ := frame.Chunk["text"].(string)
		return text, marks
	}
	send(agent.NativeAssistantStreamFrame{Type: "start"})
	placed := map[string]chatMark{"asked": {Kami: "🎉"}}
	for _, part := range []struct {
		text, shown string
		marks       map[string]chatMark
	}{{"[[re", "", nil}, {"act:🎉", "", nil}, {"]]", "", nil}, {"\n\n", "", nil}, {"Well", "Well", placed}, {" done", " done", nil}} {
		chunk := agent.ModelStreamChunk{"type": "text-delta", "index": 0, "text": part.text}
		shown, marks := send(agent.NativeAssistantStreamFrame{Type: "chunk", Chunk: chunk})
		if shown != part.shown || !reflect.DeepEqual(marks, part.marks) {
			t.Fatalf("%q became %q with %v; want %q with %v", part.text, shown, marks, part.shown, part.marks)
		}
		if chunk["text"] != part.text {
			t.Fatal("the chunk of the other followers was changed")
		}
	}
	block := agent.ModelStreamChunk{"type": "text", "text": "[[react:🎉]]\n\nWell done"}
	frame, _, err := reply.forward(agent.NativeAssistantStreamFrame{Type: "chunk", Chunk: agent.ModelStreamChunk{"type": "block-end", "index": 0, "block": block}})
	if err != nil {
		t.Fatal(err)
	}
	if got := frame.Chunk["block"].(map[string]any)["text"]; got != "Well done" || block["text"] != "[[react:🎉]]\n\nWell done" {
		t.Fatalf("whole block = %q, original %q", got, block["text"])
	}

	// This attempt was dropped, so nothing was saved and its reaction goes.
	if _, marks := send(agent.NativeAssistantStreamFrame{Type: "end"}); !reflect.DeepEqual(marks, map[string]chatMark{"asked": {}}) {
		t.Fatalf("marks after a dropped reply = %v", marks)
	}
	send(agent.NativeAssistantStreamFrame{Type: "start"})
	if text, _ := send(agent.NativeAssistantStreamFrame{Type: "chunk", Chunk: agent.ModelStreamChunk{"type": "text-delta", "text": "[1] First"}}); text != "[1] First" {
		t.Fatalf("ordinary text was held back: %q", text)
	}
}

func TestLiveReplyContinuesFromABaseline(t *testing.T) {
	reply := liveReply{worker: liveReplyWorker("user")}
	baseline := reply.baseline(agent.NativeAssistantStreamBaseline{ActiveAttempt: &agent.NativeAssistantStreamAttemptBaseline{
		AttemptID: "a", NextIndex: 2, Stream: []any{map[string]any{"type": "text-chunks", "index": 0, "texts": []any{"[[react:", "🎉"}}},
	}})
	if texts := baseline.ActiveAttempt.Stream[0].(map[string]any)["texts"]; !reflect.DeepEqual(texts, []any{"", ""}) {
		t.Fatalf("baseline = %q", texts)
	}
	frame, marks, err := reply.forward(agent.NativeAssistantStreamFrame{Type: "chunk", Chunk: agent.ModelStreamChunk{"type": "text-delta", "index": 0, "text": "]]\nHi"}})
	if err != nil || frame.Chunk["text"] != "Hi" || marks["asked"].Kami != "🎉" {
		t.Fatalf("next chunk = %v with %v, %v", frame.Chunk, marks, err)
	}
}

func TestLiveReactionToAScheduledTaskHasNoPlace(t *testing.T) {
	reply := liveReply{worker: liveReplyWorker("schedule")}
	frame, marks, err := reply.forward(agent.NativeAssistantStreamFrame{Type: "chunk", Chunk: agent.ModelStreamChunk{"type": "text-delta", "text": "[[react:⏰]] Go"}})
	if err != nil || frame.Chunk["text"] != "Go" || len(marks) != 0 {
		t.Fatalf("chunk = %v with %v, %v", frame.Chunk, marks, err)
	}
}
