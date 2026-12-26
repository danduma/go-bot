package host

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"kami/harness/agent"
	"kami/harness/memory"
	sessionformat "kami/harness/session"
	"kami/internal/cliagents/tasks"
	"kami/internal/connectors"
	"kami/internal/hostruntime"
	"kami/internal/httpapi"
	"kami/internal/proactive"
)

// checkDesk is a Host whose model is scripted for each of its parts: the chat, the choice of
// notes, and the checker. The rest is what the Host itself runs.
type checkDesk struct {
	*dutyDesk
	mu     sync.Mutex
	asked  string // the owner's last words
	checks []checkRequest

	answer  func(body string) []any // the chat's answer to the owner
	correct func(body string) []any // and to what a check found
	check   func(r checkRequest) []any
	policy  string // of recall, for the next chat
	notes   string // the choice for each message
}

// checkRequest is one request of the checker, as its model gets it.
type checkRequest struct {
	number int // within one check, from 1
	input  string
	last   string // the last tool result
	tools  []string
}

func (r checkRequest) section(name string) string {
	_, rest, _ := strings.Cut(r.input, "<"+name+">\n")
	text, _, _ := strings.Cut(rest, "\n</"+name+">")
	return text
}

const relayBegins = "A second look at one of your earlier answers"

func newCheckDesk(t *testing.T) *checkDesk {
	t.Helper()
	d := &checkDesk{policy: "scout", notes: `{"notes":[],"dates":[]}`}
	d.correct = func(string) []any { return backgroundText("Small correction, I had that wrong.") }
	d.check = func(checkRequest) []any { return backgroundText("ok") }
	server := httptest.NewServer(d)
	t.Cleanup(func() { server.CloseClientConnections(); server.Close() })
	d.dutyDesk = newDutyDesk(t, server.URL)
	approval := taskApprovals{duties: d.duties, folder: d.folder, requests: d.desk.Get, tasks: new(atomic.Pointer[tasks.Service])}
	d.b.duties, d.b.approvals = d.duties, approval
	d.b.checker = &answerChecker{ctx: d.ctx, b: d.b,
		accounts: func(workspace string) []agent.Tool {
			return d.accounts.Tools(connectors.Scope{All: true, ReadOnly: true, Unattended: true, Workspace: workspace})
		},
		approval: func(events []sessionformat.Event) json.RawMessage { return carried(approval.ofTurn(events)) }}
	t.Cleanup(func() { d.cancel(); d.b.checker.wait() })
	withNotes := func(runtime *hostruntime.NativeRuntime) {
		runtime.Factory.Memory, runtime.Factory.RecallPolicy = d.folder, d.policy
	}
	build := d.native.Build
	d.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err == nil {
			withNotes(runtime)
			runtime.TurnCommitted = func(events []sessionformat.Event) {
				d.b.observeTurn(events)
				d.b.checker.observe(id, events)
			}
		}
		return runtime, err
	}
	own := d.b.build
	d.b.build = func(id, workspace, preset string) (*hostruntime.NativeRuntime, error) {
		runtime, err := own(id, workspace, preset)
		if err == nil {
			withNotes(runtime)
		}
		return runtime, err
	}
	return d
}

func (d *checkDesk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := string(raw)
	switch {
	case strings.Contains(body, "You check an answer that Kami"):
		backgroundResponse(w, d.check(d.checkRequest(raw)))
	case strings.Contains(body, "Choose memory for this message."):
		w.Header().Set("Content-Type", "application/json") // It is not streamed.
		_ = json.NewEncoder(w).Encode(map[string]any{"id": uuid.NewString(), "status": "completed", "output": backgroundText(d.notes)})
	case strings.Contains(body, `"background_progress"`), strings.Contains(body, "Summarize the conversation ABOVE"):
		backgroundResponse(w, backgroundText("Nothing to do."))
	default:
		d.mu.Lock()
		asked, _ := json.Marshal(d.asked)
		d.mu.Unlock()
		if strings.LastIndex(body, relayBegins) > strings.LastIndex(body, string(asked[1:len(asked)-1])) {
			backgroundResponse(w, d.correct(body))
		} else {
			backgroundResponse(w, d.answer(body))
		}
	}
}

func (d *checkDesk) checkRequest(raw []byte) checkRequest {
	var body struct {
		Input []struct {
			Type, Role string
			Content    json.RawMessage
			Output     json.RawMessage
		}
		Tools []struct{ Name string }
	}
	_ = json.Unmarshal(raw, &body)
	request := checkRequest{number: 1}
	for _, item := range body.Input {
		if item.Role == "user" {
			var parts []struct{ Text string }
			_ = json.Unmarshal(item.Content, &parts)
			for _, part := range parts {
				request.input += part.Text
			}
		}
		if item.Type == "function_call_output" {
			request.number++
			if json.Unmarshal(item.Output, &request.last) != nil {
				request.last = string(item.Output)
			}
		}
	}
	for _, tool := range body.Tools {
		request.tools = append(request.tools, tool.Name)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.checks = append(d.checks, request)
	return request
}

func (d *checkDesk) requests() []checkRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.checks)
}

func (d *checkDesk) on(t *testing.T) {
	t.Helper()
	chats, err := d.native.List(t.Context(), "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, chat := range chats.Sessions {
		if d.native.IsMainSession(chat.ID) {
			if err := d.b.service.Configure(true, chat.ID); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("there is no main chat")
}

func (d *checkDesk) open(t *testing.T) string {
	t.Helper()
	chat := uuid.NewString()
	if _, err := d.native.Activate(t.Context(), chat, false); err != nil {
		t.Fatal(err)
	}
	return chat
}

// say does not wait for the answer.
func (d *checkDesk) say(t *testing.T, chat, text string) {
	t.Helper()
	d.mu.Lock()
	d.asked = text
	d.mu.Unlock()
	runtime, ok := d.native.Session(chat)
	if !ok {
		t.Fatal("the chat is closed")
	}
	if _, err := runtime.SubmitText(t.Context(), text); err != nil {
		t.Fatal(err)
	}
}

type said struct {
	relay, answer, bubble string
	seq, end              uint64
}

// turns are what a chat has finished.
func (d *checkDesk) turns(t *testing.T, chat string) (out []said) {
	t.Helper()
	runtime, ok := d.native.Session(chat)
	if !ok {
		t.Fatal("the chat is closed")
	}
	events, err := runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	var now said
	start := 0
	for i, event := range events {
		switch event.Type {
		case "turn/start":
			now, start = said{}, i
		case "user/message":
			if strings.Contains(string(event.Data), relayBegins) {
				var message ownerInput
				_ = json.Unmarshal(event.Data, &message)
				now.relay = message.text()
			}
		case "assistant/message":
			if text := visibleText(event); text != "" {
				now.answer, now.seq, now.bubble = text, event.Seq, sessionformat.MessageBubble(events[start:i+1], event.Seq)
			}
		case "turn/end":
			now.end = event.Seq
			out = append(out, now)
		}
	}
	return out
}

func (d *checkDesk) updates(t *testing.T, chat string) map[string]sessionformat.MessageUpdate {
	t.Helper()
	runtime, _ := d.native.Session(chat)
	events, err := runtime.DurableSessionEvents()
	if err != nil {
		t.Fatal(err)
	}
	marks, err := sessionformat.FoldChatMarks(events)
	if err != nil {
		t.Fatal(err)
	}
	return marks.Updates
}

func (d *checkDesk) checked() {
	d.b.checker.wait()
}

func correction(text string, costly bool) []any {
	return backgroundCall(proactive.MessageOwnerTool, map[string]any{"kind": "correction", "text": text, "costly": costly, "reason": "The ticket says so."})
}

type plannedMistake struct {
	id, question, answer, wrong, correct string
}

// plannedMistakes are the prepared answers of the talks in sim/cases/chat.
func plannedMistakes(t *testing.T) (found []plannedMistake) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "sim", "cases", "chat", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var talks struct {
			Cases []struct {
				ID      string
				Lines   []struct{ Who, Text string }
				Mistake *struct{ Answer, Wrong, Correct string }
			}
		}
		if err := yaml.Unmarshal(raw, &talks); err != nil {
			t.Fatal(err)
		}
		for _, talk := range talks.Cases {
			if talk.Mistake == nil {
				continue
			}
			question := ""
			for _, line := range talk.Lines {
				if line.Who == "owner" {
					question = line.Text
				}
			}
			found = append(found, plannedMistake{talk.ID, strings.TrimSpace(question), strings.TrimSpace(talk.Mistake.Answer), talk.Mistake.Wrong, talk.Mistake.Correct})
		}
	}
	if len(found) != 10 {
		t.Fatalf("%d prepared mistakes, not 10", len(found))
	}
	return found
}

// The scripted checker stands for one that knows the right value. What is tested is all that
// the Host does around it, for every prepared mistake: the answer is checked, a wrong one gets
// one correction and its mark, and the same answer with the right value is left alone.
func TestPlantedMistakesAreCorrectedAndRightAnswersLeftAlone(t *testing.T) {
	d := newCheckDesk(t)
	d.on(t)
	for _, mistake := range plannedMistakes(t) {
		for _, planted := range []bool{true, false} {
			name, answer := mistake.id+"/right", strings.Replace(mistake.answer, mistake.wrong, mistake.correct, 1)
			if planted {
				name, answer = mistake.id+"/planted", mistake.answer
			}
			t.Run(name, func(t *testing.T) {
				d.answer = func(string) []any { return backgroundText(answer) }
				d.check = func(r checkRequest) []any {
					if r.section("answer") == mistake.answer {
						return correction("It is "+mistake.correct+", not "+mistake.wrong+".", false)
					}
					return backgroundText("ok")
				}
				d.correct = func(string) []any { return backgroundText("Correction: " + mistake.correct + ".") }
				before := len(d.requests())
				chat := d.open(t)
				d.say(t, chat, mistake.question)
				want := 1
				if planted {
					want = 2
				}
				eventually(t, "the answer is checked", func() bool { return len(d.requests()) > before })
				d.checked()
				eventually(t, "the chat is done", func() bool { return len(d.turns(t, chat)) == want })
				eventually(t, "nothing waits", func() bool { return len(d.b.service.Snapshot().Messages) == 0 })
				d.checked()
				requests, turns := d.requests()[before:], d.turns(t, chat)
				if len(requests) != 1 || len(turns) != want {
					t.Fatalf("%d requests to the checker, %d turns", len(requests), len(turns))
				}
				if got := requests[0]; got.section("answer") != answer || !strings.HasSuffix(got.section("question"), "\n"+mistake.question) {
					t.Fatalf("the checker was asked %q", got.input)
				}
				updates := d.updates(t, chat)
				if !planted {
					if len(updates) != 0 {
						t.Fatalf("%+v", updates)
					}
					return
				}
				if !strings.Contains(turns[1].relay, "It is "+mistake.correct) || len(updates) != 1 || updates[turns[0].bubble] != (sessionformat.MessageUpdate{MessageID: turns[1].bubble, Seq: turns[1].seq}) {
					t.Fatalf("%+v, updates %+v", turns, updates)
				}
			})
		}
	}
	if sent := d.b.service.Snapshot().Sent; len(sent) != 0 {
		t.Fatalf("corrections count as the background Agent's own messages: %v", sent)
	}
}

// Clients read the mark from the transcript, on the answer that was wrong.
func TestAnUpdatedAnswerLeadsToItsCorrection(t *testing.T) {
	d := newCheckDesk(t)
	d.on(t)
	reader := &sessionformat.FileHistoryReader{}
	d.native.ReadHistory = func(ctx context.Context, id string, q sessionformat.HistoryRequest) (sessionformat.HistoryWindow, error) {
		return reader.Read(ctx, d.b.store(d.native.WorkspaceForSession(id)), id, q)
	}
	d.answer = func(string) []any { return backgroundText("Your train leaves at 15:12.") }
	d.check = func(checkRequest) []any { return correction("It leaves at 14:52, not 15:12.", true) }
	d.correct = func(string) []any { return backgroundText("Your train leaves at 14:52, not at 15:12 as I said.") }
	chat := d.open(t)
	d.say(t, chat, "when's my train")
	eventually(t, "the correction is there", func() bool { return len(d.turns(t, chat)) == 2 })
	turns := d.turns(t, chat)

	gin.SetMode(gin.ReleaseMode)
	server := httptest.NewServer(httpapi.NewNativeHostHTTP(d.native, httpapi.NativeWorkerHTTPOptions{}))
	defer server.Close()
	response, err := http.Get(server.URL + "/v1/sessions/" + chat + "/transcript")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	var page struct {
		Marks map[string]struct {
			Updated *sessionformat.MessageUpdate
		}
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	if mark := page.Marks[turns[0].bubble]; len(page.Marks) != 1 || mark.Updated == nil || mark.Updated.MessageID != turns[1].bubble || mark.Updated.Seq != turns[1].seq {
		t.Fatalf("%+v, turns %+v", page.Marks, turns)
	}
	if bytes.Contains(raw, []byte(relayBegins)) {
		t.Fatal("clients get the Host's request")
	}
}

// The checker reads the notes that the answer had, and has nothing that changes anything.
func TestTheCheckerHasTheSameNotesAndOnlyReads(t *testing.T) {
	d := newCheckDesk(t)
	d.on(t)
	source := memory.Source{By: "owner"}
	for _, note := range []memory.Note{
		{Path: "me/core.md", Type: "Profile", Title: "Core", Body: "Lives in Salzburg."},
		{Path: "topics/travel/munich.md", Type: "Note", Title: "Trip to Munich", Body: "The train leaves at 14:52 from platform 4."},
		{Path: "people/anna.md", Type: "Person", Title: "Anna", Body: "Has a dog named Pixel."},
	} {
		if _, _, err := d.folder.Save(t.Context(), note, source); err != nil {
			t.Fatal(err)
		}
	}
	d.policy = "folder" // With this one, a chat reads a note itself.
	d.answer = func(body string) []any {
		if !strings.Contains(body, "Has a dog named") {
			return backgroundCall("memory", map[string]any{"action": "read", "path": "people/anna.md"})
		}
		return backgroundText("The dog is named Pixel.")
	}
	chat := d.open(t)
	d.say(t, chat, "what is anna's dog called?")
	eventually(t, "the check has begun", func() bool { return len(d.requests()) == 1 })
	d.checked()
	if r := d.requests()[0]; !strings.Contains(r.section("tool_calls"), "Has a dog named Pixel") || !strings.Contains(r.section("notes"), "Lives in Salzburg") || strings.Contains(r.input, "Learning from the owner") {
		t.Fatalf("%s", r.input)
	}

	d.policy, d.checks = "scout", nil
	d.notes = `{"notes":[{"path":"topics/travel/munich.md"}],"dates":[]}`
	d.answer = func(string) []any { return backgroundText("Your train leaves at 14:52.") }
	calls := [][]any{
		backgroundCall("memory", map[string]any{"action": "save", "path": "topics/travel/munich.md", "body": "It leaves at 15:12."}),
		backgroundCall("memory", map[string]any{"action": "forget", "path": "people/anna.md"}),
		backgroundCall("writefile", map[string]any{"file_path": "x.txt", "content": "x"}),
		backgroundCall("shellexecute", map[string]any{"command": "touch x.txt"}),
		backgroundCall("connected_api", deleteItem(1)),
		backgroundCall("schedule_create", map[string]any{"title": "x", "prompt": "x"}),
		backgroundCall("memory", map[string]any{"action": "read", "path": "people/anna.md"}),
	}
	d.check = func(r checkRequest) []any {
		if r.number <= len(calls) {
			return calls[r.number-1]
		}
		return backgroundText("ok")
	}
	chat = d.open(t)
	d.say(t, chat, "when's my train")
	eventually(t, "the check has ended", func() bool { return len(d.requests()) == len(calls)+1 })
	d.checked()

	requests := d.requests()
	for i, request := range requests[1:] {
		refused := strings.Contains(request.last, "can only be searched and read") || strings.Contains(strings.ToLower(request.last), "tool") && !strings.Contains(request.last, "Pixel")
		if reads := i == len(calls)-1; reads == refused || reads && !strings.Contains(request.last, "Pixel") {
			t.Errorf("call %d returned %q", i+1, request.last)
		}
	}
	allowed := append([]string{"memory", "connected_search", "connected_read", proactive.MessageOwnerTool}, checkerTools...)
	for _, name := range requests[0].tools {
		if !slices.Contains(allowed, name) {
			t.Errorf("the checker has %s", name)
		}
	}
	for _, name := range allowed[:4] {
		if !slices.Contains(requests[0].tools, name) {
			t.Errorf("the checker has no %s in %v", name, requests[0].tools)
		}
	}
	notes := requests[0].section("notes")
	if !strings.Contains(notes, "platform 4") || !strings.Contains(notes, "Lives in Salzburg") || strings.Contains(notes, "Pixel") {
		t.Fatalf("notes %q", notes)
	}
	if note, err := d.folder.Read("topics/travel/munich.md"); err != nil || !strings.Contains(note.Text(), "14:52") {
		t.Fatalf("%+v %v", note, err)
	}
	if made := d.web.made(); len(made) != 0 {
		t.Fatalf("the checker changed an account: %v", made)
	}
	if turns := d.turns(t, chat); len(turns) != 1 {
		t.Fatalf("%+v", turns)
	}
	// Its own session is not one of the account's.
	chats, err := d.native.List(t.Context(), "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, each := range chats.Sessions {
		if header, err := findHostSession(t.Context(), d.root, each.ID); err != nil || header.AgentPreset == checkerPresetID {
			t.Fatalf("%+v %v", header, err)
		}
	}
}

// While the checker thinks, the owner writes about something else. An ordinary mistake is
// dropped; for a costly one the checker first reads what they wrote.
func TestACorrectionIsDroppedWhenTheOwnerHasMovedOn(t *testing.T) {
	for _, costly := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "costly"}[costly], func(t *testing.T) {
			d := newCheckDesk(t)
			d.on(t)
			reached, release := make(chan struct{}, 1), make(chan struct{})
			d.answer = func(body string) []any {
				if strings.Contains(body, "thanks, and good night") {
					return backgroundText("Good night!")
				}
				return backgroundText("Your train leaves at 15:12.")
			}
			d.check = func(r checkRequest) []any {
				if !strings.Contains(r.section("answer"), "15:12") {
					return backgroundText("ok")
				}
				if r.number == 1 {
					reached <- struct{}{}
					<-release
				}
				return correction("It leaves at 14:52, not 15:12.", costly)
			}
			chat := d.open(t)
			d.say(t, chat, "when's my train")
			<-reached
			d.say(t, chat, "thanks, and good night")
			eventually(t, "the owner has the next answer", func() bool { return len(d.turns(t, chat)) == 2 })
			close(release)
			d.checked()
			if !costly {
				eventually(t, "nothing waits", func() bool { return len(d.b.service.Snapshot().Messages) == 0 })
				if turns := d.turns(t, chat); len(turns) != 2 || len(d.updates(t, chat)) != 0 || len(d.requests()) != 1 {
					t.Fatalf("%+v", turns)
				}
				return
			}
			requests := d.requests()
			if len(requests) != 2 || !strings.HasPrefix(requests[1].last, "Not sent yet.") || !strings.Contains(requests[1].last, "good night") {
				t.Fatalf("%+v", requests)
			}
			eventually(t, "the correction is there", func() bool { return len(d.turns(t, chat)) == 3 })
			turns, updates := d.turns(t, chat), d.updates(t, chat)
			if updates[turns[0].bubble].MessageID != turns[2].bubble || len(updates) != 1 {
				t.Fatalf("%+v %+v", turns, updates)
			}
		})
	}
}

// The owner can also write between the check and the delivery. What was accepted before is
// looked at again in the chat, together with everything said until then.
func TestAWaitingCorrectionIsLookedAtAgain(t *testing.T) {
	for _, costly := range []bool{false, true} {
		d := newCheckDesk(t)
		d.on(t)
		writing, release := make(chan struct{}, 1), make(chan struct{})
		d.answer = func(body string) []any {
			if strings.Contains(body, "what about the way back") {
				writing <- struct{}{}
				<-release
				return backgroundText("At seven.")
			}
			return backgroundText("Your train leaves at three.")
		}
		chat := d.open(t)
		d.say(t, chat, "hello")
		eventually(t, "the first answer is there", func() bool { return len(d.turns(t, chat)) == 1 })
		first := d.turns(t, chat)[0]
		d.checked()
		d.say(t, chat, "what about the way back")
		<-writing
		m := proactive.OwnerMessage{ID: uuid.NewString(), Text: "It leaves at 14:52.", Chat: chat, Chance: 1, Reason: "x",
			Answer: &proactive.CheckedAnswer{MessageID: first.bubble, EndSeq: first.end, Kind: "correction", Costly: costly, Text: first.answer}}
		if _, err := d.b.service.MessageOwner(t.Context(), m); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond) // Far longer than a delivery takes here.
		if turns := d.turns(t, chat); len(turns) != 1 || len(d.b.service.Snapshot().Messages) != 1 {
			t.Fatalf("it did not wait for the end of the exchange: %+v", turns)
		}
		runtime, _ := d.native.Session(chat)
		if events, _ := runtime.DurableSessionEvents(); strings.Contains(string(mustJSON(events)), relayBegins) {
			t.Fatal("the correction is in the middle of an exchange")
		}
		close(release)
		eventually(t, "nothing waits", func() bool { return len(d.b.service.Snapshot().Messages) == 0 })
		want := map[bool]int{false: 2, true: 3}[costly]
		eventually(t, "the chat is done", func() bool { return len(d.turns(t, chat)) == want })
		turns := d.turns(t, chat)
		if turns[1].relay != "" || costly != (len(d.updates(t, chat)) == 1) || costly && turns[2].relay == "" {
			t.Fatalf("costly %v: %+v", costly, turns)
		}
	}
}

func mustJSON(value any) []byte {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return raw
}

func TestSmallTalkAndUnattendedWorkAreNotChecked(t *testing.T) {
	d := newCheckDesk(t)
	d.answer = func(string) []any { return backgroundText("Your train leaves at 15:12.") }
	chat := d.open(t)
	d.say(t, chat, "when's my train")
	eventually(t, "the answer is there", func() bool { return len(d.turns(t, chat)) == 1 })
	d.on(t)
	d.answer = func(string) []any { return backgroundText("You're welcome!") }
	d.say(t, chat, "thanks")
	eventually(t, "the answer is there", func() bool { return len(d.turns(t, chat)) == 2 })
	d.checked()
	if got := d.requests(); len(got) != 0 {
		t.Fatalf("checked %+v", got)
	}
}

// The composition is for the Host alone.
func TestNoChatCanBeTheChecker(t *testing.T) {
	if !internalPreset(checkerPresetID) || !internalPreset(proactive.PresetID) || internalPreset("standard") {
		t.Fatal("wrong compositions are internal")
	}
	if _, err := newHostPresetRegistry().Resolve(t.Context(), checkerPresetID); err != nil {
		t.Fatal(err)
	}
}
