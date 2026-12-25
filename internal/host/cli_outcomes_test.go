package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/harness/attachments"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/cliagents/tasks"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/hostruntime"
	"kami/internal/inputattachments"
	"kami/internal/testsupport/clifixture"
)

// chatSaid returns the text of what was saved in a chat.
func chatSaid(t *testing.T, native *hostruntime.NativeHost, chat string) string {
	t.Helper()
	runtime, ok := native.Session(chat)
	if !ok {
		return ""
	}
	events, err := runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, event := range events {
		if event.Type == "user/message" || event.Type == "assistant/message" {
			out.WriteString(event.Type + " " + string(event.Data) + "\n")
		}
	}
	return out.String()
}

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not in time: " + what)
		}
	}
}

func parentChat(t *testing.T) (*hostruntime.NativeHost, string) {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { backgroundResponse(w, backgroundText("Heard it.")) }))
	t.Cleanup(func() { backend.CloseClientConnections(); backend.Close() })
	native := newBackgroundFixture(t, t.TempDir(), uuid.NewString(), backend.URL, false).native
	chat := uuid.NewString()
	if _, err := native.Activate(t.Context(), chat, false); err != nil {
		t.Fatal(err)
	}
	return native, chat
}

func taskInput(blocks ...enginebridge.ContentBlock) enginebridge.Input {
	blocks = append([]enginebridge.ContentBlock{{Type: "text", Text: "work"}}, blocks...)
	return enginebridge.Input{Observations: []enginebridge.Observation{{SourceRef: "chat", Author: enginebridge.Author{Kind: "user", Label: "User"}, Content: blocks}}}
}

// The whole way through the Host: files from its store reach the task's folder, and with
// no account to do the work, the chat that asked hears why and answers.
func TestHostTaskGetsAttachmentsAndItsChatHearsTheOutcome(t *testing.T) {
	settings, _ := hostTestAccount(t)
	native, chat := parentChat(t)
	home, root := t.TempDir(), t.TempDir()
	store := inputattachments.Store{Files: attachments.FileStore{Root: home}, Images: attachments.Store{API: attachments.LocalObjectAPI{Root: home}}}
	h, err := openHostCLIAgents(t.Context(), root, clifixture.Unconfined{}, func(bool) []string { return nil }, settings, func(string, any) {}, taskChat(native, store), taskHooks{})
	if err != nil || h == nil {
		t.Fatal(h, err)
	}
	t.Cleanup(func() { _ = h.Close(context.Background()) })
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var blocks []enginebridge.ContentBlock
	for _, upload := range []enginebridge.ResourceUpload{
		{Name: "notes.txt", MediaType: "text/plain", Reader: strings.NewReader("the notes")},
		{Name: "picture.png", MediaType: "image/png", Reader: bytes.NewReader(picture.Bytes())},
	} {
		ref, err := store.Save(t.Context(), upload)
		if err != nil {
			t.Fatal(err)
		}
		kind, _, _ := strings.Cut(upload.MediaType, "/")
		if kind == "text" {
			kind = "file"
		}
		blocks = append(blocks, enginebridge.ContentBlock{Type: kind, Resource: &ref})
	}
	s, err := h.Engine.Create(t.Context(), enginebridge.SessionOptions{Workspace: t.TempDir(), Parent: chat})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(t.Context(), taskInput(blocks...)); err != nil {
		t.Fatal(err)
	}
	copied, err := filepath.Glob(filepath.Join((cliagents.Folders{Root: root}).Session(s.Ref().Handle), "files", "*"))
	if err != nil || len(copied) != 2 {
		t.Fatal(copied, err)
	}
	for _, path := range copied {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(path, "notes.txt") && string(data) != "the notes" {
			t.Fatalf("%q", data)
		}
		if strings.HasSuffix(path, ".png") {
			if _, err := png.Decode(bytes.NewReader(data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	eventually(t, "the chat answers the failure", func() bool {
		said := chatSaid(t, native, chat)
		return strings.Contains(said, "Task "+s.Ref().Handle+" failed: There is no agent account") && strings.Contains(said, "Heard it.")
	})
	// An unknown file is refused before the task is accepted.
	_, err = s.Submit(t.Context(), taskInput(enginebridge.ContentBlock{Type: "file", Resource: &enginebridge.ResourceRef{Handle: "unknown", Name: "x"}}))
	if f := enginebridge.Failure(err, "", ""); f == nil || !f.Rejected {
		t.Fatal(err)
	}
}

// recordedCodex runs the real driver and engine against a recorded conversation.
type recordedCodex struct {
	t    *testing.T
	path string
}

func (recordedCodex) Pick(context.Context, cliagents.Request) (cliagents.Picked, error) {
	return cliagents.Picked{Account: cliagents.Account{ID: "recorded", CLI: cliagents.Codex, Enabled: true}}, nil
}
func (b recordedCodex) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	env := clifixture.Environment(b.t, b.path)
	conn, err := (driver.Codex{}).Open(ctx, driver.Options{SessionID: o.SessionID, Workspace: o.Workspace, Process: func(context.Context) (driver.Lease, error) { return driver.Lease{Environment: env}, nil }})
	if err != nil {
		return nil, err
	}
	return &cliagents.Connection{Conn: conn}, nil
}
func (recordedCodex) Observe(string, driver.Event)                 {}
func (recordedCodex) RanOut(string, string, time.Time)             {}
func (recordedCodex) Forget(context.Context, string, string) error { return nil }
func (recordedCodex) Activity() (bool, time.Time)                  { return false, time.Time{} }

func TestFinishedTaskWakesItsChatOnceAlsoAfterARestart(t *testing.T) {
	native, chat := parentChat(t)
	open, err := os.ReadFile(filepath.Join("..", "engineadapters", "cliagent", "testdata", "open.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "codex.jsonl")
	if err := os.WriteFile(path, append(open, []byte(`{"in":{"id":3,"jsonrpc":"2.0","method":"turn/start","params":{"clientUserMessageId":"$first","...":true}}}
{"out":{"id":3,"result":{"turn":{"id":"turn"}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"turn"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn","item":{"type":"userMessage","id":"user-one","clientId":"$first"}}}}
{"in":{"id":4,"jsonrpc":"2.0","method":"turn/steer","params":{"clientUserMessageId":"$second","expectedTurnId":"turn","threadId":"fixture","input":"$_"}}}
{"out":{"id":4,"result":{"turnId":"turn"}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn","item":{"type":"userMessage","id":"user-two","clientId":"$second"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn","item":{"type":"agentMessage","id":"answer","text":"The page is finished."}}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn","status":"completed"}}}}
`)...), 0600); err != nil {
		t.Fatal(err)
	}
	options := taskChat(native, inputattachments.Store{})
	deliver := options.Notify
	heard := make(chan cliagent.Notice, 32)
	options.Root, options.Backend = t.TempDir(), recordedCodex{t, path}
	// The Host stops after the chat has the message and before the engine knows.
	options.Notify = func(ctx context.Context, n cliagent.Notice) error {
		if err := deliver(ctx, n); err != nil {
			return err
		}
		heard <- n
		return fmt.Errorf("the Host stopped")
	}
	e, err := cliagent.Open(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close(context.Background())
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Workspace: t.TempDir(), Parent: chat})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Submit(t.Context(), taskInput())
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first message joins the turn", func() bool {
		state, err := s.Inspect(t.Context(), first)
		if err != nil {
			t.Fatal(err)
		}
		return state.Context == "applied"
	})
	if _, err := s.(enginebridge.BoundarySession).Deliver(t.Context(), taskInput(enginebridge.ContentBlock{Type: "text", Text: "Use blue."})); err != nil {
		t.Fatal(err)
	}
	var notices []cliagent.Notice
	for len(notices) < 2 {
		select {
		case n := <-heard:
			notices = append(notices, n)
		case <-time.After(5 * time.Second):
			t.Fatal("both runs must report their outcome")
		}
	}
	if notices[0].ID == notices[1].ID || notices[0].Output == nil || notices[1].Output == nil || notices[0].Output.ID != notices[1].Output.ID {
		t.Fatalf("expected distinct notices for one output: %+v", notices)
	}
	eventually(t, "the chat answers", func() bool { return strings.Contains(chatSaid(t, native, chat), "Heard it.") })
	if said := chatSaid(t, native, chat); strings.Count(said, "The page is finished.") != 1 {
		t.Fatalf("the chat heard a shared turn more or less than once:\n%s", said)
	}
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	again := make(chan error, 8)
	options.Notify = func(ctx context.Context, n cliagent.Notice) error { err := deliver(ctx, n); again <- err; return err }
	e, err = cliagent.Open(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close(context.Background())
	for range 2 {
		select {
		case err := <-again:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the notice was not sent again after the restart")
		}
	}
	if said := chatSaid(t, native, chat); strings.Count(said, "The page is finished.") != 1 {
		t.Fatalf("the chat heard it more or less than once:\n%s", said)
	}
}

func TestTaskChatPreservesIndependentOutcomes(t *testing.T) {
	native, chat := parentChat(t)
	notify := taskChat(native, inputattachments.Store{}).Notify
	output := func(id string) *enginebridge.FinalOutput {
		return &enginebridge.FinalOutput{ID: id, Content: []enginebridge.ContentBlock{{Type: "text", Text: "Done."}}}
	}
	cases := []struct {
		name   string
		notice cliagent.Notice
		want   int
	}{
		{"first result", cliagent.Notice{ID: "task:run-1:result", Output: output("turn-1")}, 1},
		{"steer shares result", cliagent.Notice{ID: "task:run-2:result", Output: output("turn-1")}, 1},
		{"next turn has identical text", cliagent.Notice{ID: "task:run-3:result", Output: output("turn-2")}, 2},
		{"another session reuses turn id", cliagent.Notice{ID: "task:run-4:result", Session: enginebridge.SessionRef{Handle: "other"}, Output: output("turn-1")}, 3},
		{"question", cliagent.Notice{ID: "question-1", Question: &enginebridge.Interaction{ID: "q", Title: "Which color?"}}, 4},
		{"failure", cliagent.Notice{ID: "failure-1", Failure: &enginebridge.Error{Message: "Failed."}}, 5},
		{"another failure", cliagent.Notice{ID: "failure-2", Failure: &enginebridge.Error{Message: "Failed."}}, 6},
		{"stopped", cliagent.Notice{ID: "stop-1"}, 7},
		{"another stop", cliagent.Notice{ID: "stop-2"}, 8},
		{"missing output id", cliagent.Notice{ID: "task:run-5:result", Output: output("")}, 9},
		{"another missing output id", cliagent.Notice{ID: "task:run-6:result", Output: output("")}, 10},
		{"background stop reuses turn id", cliagent.Notice{ID: "task:run-1:background-stopped", Output: output("turn-1")}, 11},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := tc.notice
			n.Parent = chat
			if n.Session.Handle == "" {
				n.Session.Handle = "task"
			}
			for range 2 { // A retry must still be accepted only once.
				if err := notify(t.Context(), n); err != nil {
					t.Fatal(err)
				}
			}
			runtime, ok := native.Session(chat)
			if !ok {
				t.Fatal("parent chat disappeared")
			}
			events, err := runtime.DurableSessionEvents()
			if err != nil {
				t.Fatal(err)
			}
			accepted := 0
			for _, event := range events {
				if event.Type != "agent/inbox/spliced" {
					continue
				}
				var splice struct {
					Inserted []json.RawMessage `json:"inserted"`
				}
				if err := json.Unmarshal(event.Data, &splice); err != nil {
					t.Fatal(err)
				}
				accepted += len(splice.Inserted)
			}
			if accepted != tc.want {
				t.Fatalf("want %d accepted outcomes, got %d", tc.want, accepted)
			}
		})
	}
}

func TestTaskNews(t *testing.T) {
	session, one := enginebridge.SessionRef{Handle: "one"}, tasks.Task{ID: "one"}
	question := cliagent.Notice{Session: session, Question: &enginebridge.Interaction{ID: "q-1", Title: "Which color?", Questions: []enginebridge.InteractionQuestion{{Text: "Pick one", Options: []enginebridge.InteractionOption{{Label: "Red"}, {Label: "Blue", Description: "as now"}}}}}}
	if text, quiet := taskNews(one, question); quiet || !strings.Contains(text, "q-1") || !strings.Contains(text, "Which color?") || !strings.HasSuffix(text, "- Red\n- Blue: as now") {
		t.Fatal(text, quiet)
	}
	if text, quiet := taskNews(one, cliagent.Notice{Session: session}); !quiet || text != "Task one was stopped." {
		t.Fatal(text, quiet)
	}
	failed := cliagent.Notice{Session: session, Failure: &enginebridge.Error{Message: "used up", ResetsAt: time.Date(2027, 1, 2, 3, 4, 0, 0, time.UTC)}}
	if text, quiet := taskNews(one, failed); quiet || !strings.Contains(text, "2027-01-02 03:04 UTC") {
		t.Fatal(text, quiet)
	}
	long := cliagent.Notice{Session: session, Output: &enginebridge.FinalOutput{Content: []enginebridge.ContentBlock{{Text: strings.Repeat("é", maxOutcome)}}}}
	if text, _ := taskNews(one, long); len(text) > maxOutcome+64 || !strings.HasSuffix(text, "read_agent shows all of it.]") || strings.ContainsRune(text, '�') {
		t.Fatal(len(text))
	}
}
