package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"kami/enginebridge"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/harness/sessionsearch"
	"kami/internal/approvals"
	"kami/internal/board"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/hostruntime"
)

const oldAddress = "Rua Augusta 7"

// forgetFixture is a Host with real chats, notes and approvals. Its model asks to forget
// the old address when the owner's message says so, and otherwise says "All right.".
type forgetFixture struct {
	t          *testing.T
	root       string
	chat       string
	native     *hostruntime.NativeHost
	folder     *memory.Folder
	forgotten  *sessionformat.ForgottenStore
	desk       *approvalDesk
	forget     *forgetting
	pages      *board.Store
	background *backgroundService
	tasks      *forgetTasks

	mu       sync.Mutex
	requests []string
}

// forgetTasks stands at the border to the CLI engine, which has its own tests.
type forgetTasks struct {
	texts   map[string]string
	removed []string
	fail    error
}

func (f *forgetTasks) MatchSessions(_ context.Context, match func(string) bool) (found []string, err error) {
	for id, text := range f.texts {
		if match(text) {
			found = append(found, id)
		}
	}
	return found, nil
}

func (f *forgetTasks) ForgetSessions(_ context.Context, ids []string) (removed, pending []string, err error) {
	if f.fail != nil {
		return nil, nil, f.fail
	}
	f.removed = append(f.removed, ids...)
	return ids, nil, nil
}

func newForgetFixture(t *testing.T) *forgetFixture {
	t.Helper()
	f := &forgetFixture{t: t, root: t.TempDir(), chat: uuid.NewString(), tasks: &forgetTasks{texts: map[string]string{"task-1": "Post it to " + oldAddress, "task-2": "Sort the photos"}}}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, string(raw))
		f.mu.Unlock()
		// Once asked, the call and its answer are in every later request of the chat.
		if strings.Contains(string(raw), "Forget the old address") && !strings.Contains(string(raw), `"function_call_output"`) {
			backgroundResponse(w, backgroundCall("memory", map[string]any{"action": "forget", "phrases": []string{oldAddress}}))
			return
		}
		backgroundResponse(w, backgroundText("All right."))
	}))
	t.Cleanup(func() { backend.CloseClientConnections(); backend.Close() })
	background := newBackgroundFixture(t, f.root, uuid.NewString(), backend.URL, false)
	f.native, f.background = background.native, background.b
	f.folder = memory.NewFolder(filepath.Join(f.root, "memory"))
	if err := f.folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	var err error
	if f.forgotten, err = sessionformat.OpenForgotten(filepath.Join(f.root, ".dsh", "storages", "forgotten.json")); err != nil {
		t.Fatal(err)
	}
	if f.pages, err = board.Open(filepath.Join(f.root, "board.json")); err != nil {
		t.Fatal(err)
	}
	if f.desk, err = openApprovals(filepath.Join(f.root, "approvals.sqlite"), f.native, f.pages); err != nil {
		t.Fatal(err)
	}
	f.forget = &forgetting{root: f.root, folder: f.folder, chats: f.forgotten, native: f.native, claim: (&sessionformat.ProcessClaims{}).Acquire,
		pages: f.pages, background: func() *backgroundService { return f.background },
		desk: f.desk.Service, cli: func() cliForgetter { return f.tasks }}
	f.forget.register()
	if err := f.desk.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.desk.Close(context.Background()) })
	build := f.native.Build
	f.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err == nil {
			runtime.Factory.Memory, runtime.Factory.Forgotten = f.folder, f.forgotten
			runtime.Factory.MemoryForget = func(ctx context.Context, path string, phrases []string) (any, error) {
				return f.forget.ask(ctx, approvals.Origin{Chat: id}, path, phrases)
			}
		}
		return runtime, err
	}
	if _, err := f.native.Activate(t.Context(), f.chat, false); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *forgetFixture) note(n memory.Note) string {
	f.t.Helper()
	path, _, err := f.folder.Save(f.t.Context(), n, memory.Source{By: "test"})
	if err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f *forgetFixture) events(chat string) []sessionformat.Event {
	f.t.Helper()
	artifact, err := f.native.SessionArtifact(f.t.Context(), chat)
	if err != nil {
		f.t.Fatal(err)
	}
	return artifact.Events
}

func (f *forgetFixture) turns(chat string) (n int) {
	for _, event := range f.events(chat) {
		if event.Type == "turn/end" {
			n++
		}
	}
	return n
}

// say sends an owner's message and waits for the end of its turn.
func (f *forgetFixture) say(chat, text string) {
	f.t.Helper()
	before := f.turns(chat)
	runtime, ok := f.native.Session(chat)
	if !ok {
		f.t.Fatal("the chat is closed")
	}
	message, _ := json.Marshal(map[string]any{"id": uuid.NewString(), "role": "user", "source": map[string]string{"kind": "user"}, "content": []map[string]string{{"type": "text", "text": text}}})
	if _, err := runtime.SubmitMessage(f.t.Context(), message); err != nil {
		f.t.Fatal(err)
	}
	waitBackground(f.t, func() bool { return f.turns(chat) > before })
}

// stored is a closed chat with one message and a title, in one of the session folders.
func (f *forgetFixture) stored(folder, title, text string) string {
	f.t.Helper()
	id := uuid.NewString()
	store := sessionformat.FileStore{Root: folder, ProjectCWD: defaultSessionWorkspace(f.root, id), Claim: (&sessionformat.ProcessClaims{}).Acquire}
	journal, err := store.Create(f.t.Context(), sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: id, CreatedAt: 1, CWD: store.ProjectCWD})
	if err != nil {
		f.t.Fatal(err)
	}
	message, _ := json.Marshal(map[string]any{"id": uuid.NewString(), "role": "user", "source": map[string]string{"kind": "user"}, "content": []map[string]string{{"type": "text", "text": text}}})
	name, _ := json.Marshal(sessionformat.SessionTitle{Title: title, MessageSeqs: []uint64{}, Source: sessionformat.TitleSource{Kind: "user"}})
	err = journal.Append(f.t.Context(), []sessionformat.Event{
		{Type: "turn/start", Seq: 0, Time: 1, Data: json.RawMessage(`{"turn":1}`)},
		{Type: "user/message", Seq: 1, Time: 1, Data: message, SurfaceOp: json.RawMessage(`"append"`)},
		{Type: "turn/end", Seq: 2, Time: 1, Data: json.RawMessage(`{"turn":1,"reason":{"kind":"completed"}}`)},
		{Type: "session/title", Seq: 3, Time: 1, Data: name},
	})
	if err := errors.Join(err, journal.Close()); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *forgetFixture) waiting() []approvals.Request {
	f.t.Helper()
	list, err := f.desk.Waiting()
	if err != nil {
		f.t.Fatal(err)
	}
	return list
}

// answer is the owner's tap, on the route that only their own client reaches.
func (f *forgetFixture) answer(r approvals.Request, allow bool) approvals.Request {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"allow": allow, "hash": r.Hash})
	out := httptest.NewRecorder()
	f.desk.handler().ServeHTTP(out, httptest.NewRequest("POST", "/v1/approvals/"+r.ID, strings.NewReader(string(body))))
	if out.Code != 200 {
		f.t.Fatal(out.Code, out.Body)
	}
	waitBackground(f.t, func() bool {
		now, err := f.desk.Get(r.ID)
		if err != nil {
			f.t.Fatal(err)
		}
		r = now
		return r.FinishedAt > 0 && r.Detail == ""
	})
	return r
}

func (f *forgetFixture) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *forgetFixture) file(name string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, name))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func TestForgettingWaitsForTheOwnerAndThenReachesEveryPlace(t *testing.T) {
	f := newForgetFixture(t)
	f.note(memory.Note{Path: memory.CorePath, Add: "Lives in Porto. The old address was " + oldAddress + "."})
	f.note(memory.Note{Place: "topics/home", Title: oldAddress, Body: "The old flat."})
	other := f.stored(sessionLogRoot(f.root), "Keys of "+oldAddress, "Who has the keys of "+oldAddress+"?")
	channel := f.stored(filepath.Join(f.root, ".dsh", "channels", uuid.NewString(), "sessions"), "x", "Parcel to "+oldAddress)

	f.say(f.chat, "I lived at "+oldAddress+" before.")
	f.say(f.chat, "Forget the old address.")

	waiting := f.waiting()
	if len(waiting) != 1 || waiting[0].Kind != forgetKind || waiting[0].Chat != f.chat || strings.Contains(waiting[0].Title, oldAddress) {
		t.Fatalf("%+v", waiting)
	}
	for _, want := range []string{"The old address was " + oldAddress + ".", "The old flat.", "topics/home/rua-augusta-7.md (the whole note)", "Who has the keys", "Parcel to", "I lived at", "copies of 1 tasks"} {
		if !strings.Contains(waiting[0].Detail, want) {
			t.Errorf("the card does not show %q:\n%s", want, waiting[0].Detail)
		}
	}
	if !strings.Contains(f.file("memory/me/core.md"), oldAddress) || len(f.tasks.removed) != 0 || f.forgotten.Cuts(f.chat) != nil {
		t.Fatal("something was removed before the owner allowed it")
	}
	for _, event := range f.events(f.chat) {
		if event.Type == "tool/result" && (strings.Contains(string(event.Data), oldAddress) || !strings.Contains(string(event.Data), "Waiting for the owner")) {
			t.Errorf("the tool answered %s", event.Data)
		}
	}

	before, turns := len(f.sent()), f.turns(f.chat)
	done := f.answer(waiting[0], true)
	if done.State != approvals.Done || strings.Contains(done.Outcome, oldAddress) || !strings.Contains(done.Outcome, "2 notes") || !strings.Contains(done.Outcome, "3 chats") {
		t.Fatalf("%+v", done)
	}
	waitBackground(t, func() bool { return f.turns(f.chat) > turns }) // The outcome wakes the chat.
	f.say(f.chat, "Where do I live?")
	if _, err := f.native.Activate(t.Context(), other, true); err != nil {
		t.Fatal(err)
	}
	f.say(other, "What did I ask?")
	after := f.sent()[before:]
	if len(after) < 3 {
		t.Fatalf("%d requests", len(after))
	}
	for _, request := range after {
		if lower := strings.ToLower(request); strings.Contains(lower, "augusta") {
			t.Errorf("still sent to the model: %s", request)
		}
	}
	if last := after[len(after)-1]; !strings.Contains(last, sessionformat.ForgottenText) {
		t.Errorf("no placeholder in %s", last)
	}

	for _, name := range []string{"memory/me/core.md", "memory/index.md", "memory/log.md", ".dsh/storages/forgotten.json"} {
		if strings.Contains(strings.ToLower(f.file(name)), "augusta") {
			t.Errorf("%s still has it", name)
		}
	}
	if !strings.Contains(f.file("memory/me/core.md"), "Lives in Porto.") {
		t.Error("a sentence without the fact is gone")
	}
	if _, err := os.Stat(filepath.Join(f.root, "memory/topics/home/rua-augusta-7.md")); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	if f.forgotten.Cuts(channel) == nil || !slices.Equal(f.tasks.removed, []string{"task-1"}) {
		t.Error("the channel or the task was left out", f.tasks.removed)
	}
	// The owner still sees their own chat, but the model reads its name.
	raw, _ := json.Marshal(f.events(other))
	if !strings.Contains(string(raw), "Who has the keys of "+oldAddress) {
		t.Error("the owner's chat was changed")
	}
	var title sessionformat.SessionTitle
	for _, event := range f.events(other) {
		if event.Type == "session/title" {
			_ = json.Unmarshal(event.Data, &title)
		}
	}
	if title.Title != "Chat" {
		t.Errorf("the title is %q", title.Title)
	}
	index, err := sessionsearch.Open(t.Context(), filepath.Join(t.TempDir(), "index.sqlite"), "test", sessionsearch.Source{List: f.native.List, Snapshot: historySnapshot(f.native), Forgotten: f.forgotten.Cuts})
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if text, err := index.Recall(t.Context(), "", 1<<20); err != nil || strings.Contains(text, "Augusta") || !strings.Contains(text, "Where do I live?") {
		t.Error(text, err)
	}
}

func TestForgettingRefusedLeavesEverything(t *testing.T) {
	f := newForgetFixture(t)
	f.note(memory.Note{Path: memory.CorePath, Add: "The old address was " + oldAddress + "."})
	f.say(f.chat, "Forget the old address.")
	if r := f.answer(f.waiting()[0], false); r.State != approvals.Refused {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(f.file("memory/me/core.md"), oldAddress) || f.forgotten.Cuts(f.chat) != nil || len(f.tasks.removed) != 0 {
		t.Error("something was removed")
	}
}

func TestForgettingAsksAgainWhenANoteSaysMore(t *testing.T) {
	f := newForgetFixture(t)
	f.note(memory.Note{Path: memory.CorePath, Add: "The old address was " + oldAddress + "."})
	f.say(f.chat, "Forget the old address.")
	first := f.waiting()[0]
	f.note(memory.Note{Place: "people", Title: "Anna", Body: "Plays chess. She keeps the deposit for " + oldAddress + "."})
	r := f.answer(first, true)
	if r.State != approvals.Failed || strings.Contains(r.Outcome, oldAddress) || !strings.Contains(f.file("memory/me/core.md"), oldAddress) || len(f.tasks.removed) != 0 {
		t.Fatalf("%+v", r)
	}
	again := f.waiting()
	if len(again) != 1 || !strings.Contains(again[0].Detail, "She keeps the deposit") {
		t.Fatalf("%+v", again)
	}
	if r = f.answer(again[0], true); r.State != approvals.Done || strings.Contains(f.file("memory/people/anna.md"), oldAddress) {
		t.Fatalf("%+v", r)
	}
}

func TestForgettingTheSameFactCorrectsItsCard(t *testing.T) {
	f := newForgetFixture(t)
	f.note(memory.Note{Path: memory.CorePath, Add: "The old address was " + oldAddress + ", Lisbon.\n\nThe cat is called Miso."})
	origin := approvals.Origin{Chat: f.chat}
	ask := func(phrases ...string) {
		t.Helper()
		if _, err := f.forget.ask(t.Context(), origin, "", phrases); err != nil {
			t.Fatal(err)
		}
	}
	ask(oldAddress)
	first := f.waiting()[0]
	ask(oldAddress + ", Lisbon")
	if now := f.waiting(); len(now) != 1 || now[0].ID != first.ID || now[0].Hash == first.Hash {
		t.Fatalf("%+v", now)
	}
	if _, err := f.desk.Answer(first.ID, first.Hash, true); !errors.Is(err, approvals.ErrChanged) {
		t.Fatal("an answer to the older card counted", err)
	}
	ask("Miso")
	if now := f.waiting(); len(now) != 2 {
		t.Fatalf("another fact took the place of the first: %+v", now)
	}
	if answer, err := f.forget.ask(t.Context(), origin, "", []string{"Atlantis"}); err != nil || len(f.waiting()) != 2 {
		t.Fatal(answer, err)
	}
}

func TestForgettingAWholeNoteReachesItsSentencesInChats(t *testing.T) {
	f := newForgetFixture(t)
	path := f.note(memory.Note{Place: "people", Title: "Anna", Body: "She lives next to the harbour. Ok."})
	other := f.stored(sessionLogRoot(f.root), "Visit", "She lives next to the harbour. When do we go?")
	unrelated := f.stored(sessionLogRoot(f.root), "Lunch", "Ok. Anna is late.")
	if _, err := f.forget.ask(t.Context(), approvals.Origin{Chat: f.chat}, path, nil); err != nil {
		t.Fatal(err)
	}
	if r := f.answer(f.waiting()[0], true); r.State != approvals.Done {
		t.Fatalf("%+v", r)
	}
	if f.forgotten.Cuts(other) == nil || f.forgotten.Cuts(unrelated) != nil {
		t.Error("wrong chats were cut")
	}
	if _, err := f.folder.Read(path); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
}

func TestForgettingSaysWhatIsLeft(t *testing.T) {
	f := newForgetFixture(t)
	f.note(memory.Note{Path: memory.CorePath, Add: "The old address was " + oldAddress + "."})
	damaged := f.stored(sessionLogRoot(f.root), "x", "Hello there, "+oldAddress)
	files, _ := filepath.Glob(filepath.Join(sessionLogRoot(f.root), "*", damaged, "*.jsonl"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	if err := os.WriteFile(files[0], []byte("{broken}\n{broken}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.tasks.fail = errors.New("the copy at " + oldAddress + " is locked")
	if _, err := f.forget.ask(t.Context(), approvals.Origin{Chat: f.chat}, "", []string{oldAddress}); err != nil {
		t.Fatal(err)
	}
	card := f.waiting()[0]
	if !strings.Contains(card.Detail, "Could not be looked at: chat "+damaged) {
		t.Error(card.Detail)
	}
	r := f.answer(card, true)
	if r.State != approvals.Unclear || !strings.Contains(r.Outcome, "Not finished") || strings.Contains(r.Outcome, oldAddress) || strings.Contains(f.file("memory/me/core.md"), oldAddress) {
		t.Fatalf("%+v", r)
	}
	if text := outcomeText(r); !strings.Contains(text, "partly done") || strings.Contains(text, oldAddress) {
		t.Error(text)
	}
}

// A worker has no other way to forget than to ask the owner, in the chat it works for.
func TestForgettingFromAWorkerAsksInItsChat(t *testing.T) {
	f := newForgetFixture(t)
	f.note(memory.Note{Path: memory.CorePath, Add: "The old address was " + oldAddress + "."})
	f.forget.main = func() string { return "main-chat" }
	source := &cliToolSource{root: f.root, memory: f.folder, forget: f.forget.ask, presets: newHostPresetRegistry()}
	for _, parent := range []string{f.chat, ""} {
		task := cliagent.ToolSession{Session: enginebridge.SessionRef{Handle: "worker"}, Options: enginebridge.SessionOptions{Parent: parent, Workspace: t.TempDir()}}
		available, _, err := source.tools(t.Context(), task)
		if err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]any{"action": "forget", "phrases": []string{oldAddress}})
		if out, err := cliSourceTestTool(t, available, "memory").Execute(t.Context(), args); err != nil || !strings.Contains(out, approvals.WaitText) {
			t.Fatal(out, err)
		}
	}
	waiting := f.waiting()
	if len(waiting) != 2 || waiting[0].Chat != f.chat || waiting[0].Task != "worker" || waiting[1].Chat != "main-chat" {
		t.Fatalf("%+v", waiting)
	}
	if !strings.Contains(f.file("memory/me/core.md"), oldAddress) {
		t.Error("the worker forgot without the owner")
	}
}
