package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	sessionformat "kami/harness/session"
	"kami/internal/approvals"
	"kami/internal/board"
	"kami/internal/connectors"
	"kami/internal/hostruntime"
	"kami/internal/httpapi"
	mcpconfig "kami/mcp"
)

// deskFixture is a Host with real chats and one kind of change, which counts how
// often it was made.
type deskFixture struct {
	*approvalDesk
	t        *testing.T
	pages    *board.Store
	http     http.Handler // of the chats
	made     atomic.Int32
	archived atomic.Bool
	chat     string
}

func newDeskFixture(t *testing.T, answer string) *deskFixture {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { backgroundResponse(w, backgroundText(answer)) }))
	t.Cleanup(func() { backend.CloseClientConnections(); backend.Close() })
	root := t.TempDir()
	native := newBackgroundFixture(t, root, uuid.NewString(), backend.URL, false).native
	pages, err := board.Open(filepath.Join(root, "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := &deskFixture{t: t, pages: pages, chat: uuid.NewString()}
	native.Archived = func(id string) (bool, error) { return id == f.chat && f.archived.Load(), nil }
	native.SaveArchive = func(context.Context, string) error { f.archived.Store(true); return nil }
	if f.approvalDesk, err = openApprovals(filepath.Join(root, "approvals.sqlite"), native, pages); err != nil {
		t.Fatal(err)
	}
	f.Register("send", func(context.Context, approvals.Request) (string, error) { f.made.Add(1); return "Sent.", nil })
	f.connections = func() ([]connectors.Connection, error) {
		return []connectors.Connection{{ID: "gmail", Name: "Gmail", Status: connectors.NeedsSignIn}, {ID: "github", Status: connectors.Connected}}, nil
	}
	f.servers = func() []mcpconfig.ManagedServerView {
		waits := mcpconfig.ManagedServerStatus{State: "waiting-authorization"}
		return []mcpconfig.ManagedServerView{{Name: "gmail", Status: waits}, {Name: "notes", Status: waits}}
	}
	if err := f.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close(context.Background()) })
	f.http = httpapi.NewNativeHostHTTP(native, httpapi.NativeWorkerHTTPOptions{OwnerTyped: f.ownerTyped})
	if _, err := native.Activate(t.Context(), f.chat, false); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *deskFixture) ask(task string) approvals.Request {
	f.t.Helper()
	r, err := f.Create(approvals.Draft{Kind: "send", Origin: approvals.Origin{Chat: f.chat, Task: task}, Card: approvals.Card{Title: "Send an email?", Detail: "To: ann@example.com"}})
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *deskFixture) call(handler http.Handler, method, path, body string, want int) string {
	f.t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, request)
	if out.Code != want {
		f.t.Fatalf("%s %s: %d %s", method, path, out.Code, out.Body)
	}
	return out.Body.String()
}

func (f *deskFixture) say(id, text string) {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"content": text})
	f.call(f.http, "POST", "/v1/sessions/"+f.chat+"/messages?id="+id, string(body), 202)
}

func (f *deskFixture) state(r approvals.Request) string {
	f.t.Helper()
	r, err := f.Get(r.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return r.State
}

// journal is everything that was saved in the chat.
func (f *deskFixture) journal() string {
	runtime, ok := f.native.Session(f.chat)
	if !ok {
		return ""
	}
	events, err := runtime.DurableSessionEvents()
	if err != nil {
		f.t.Fatal(err)
	}
	var out strings.Builder
	for _, event := range events {
		out.WriteString(event.Type + " " + string(event.Data) + "\n")
	}
	return out.String()
}

func TestAnAllowedChangeIsMadeOnceAndItsChatHearsOfIt(t *testing.T) {
	f := newDeskFixture(t, "All right.")
	events, stop := f.native.SubscribeHostEvents()
	defer stop()
	r := f.ask("")
	var asked hostruntime.HostEvent
	for asked.Type != "approval.changed" {
		select {
		case asked = <-events:
		case <-time.After(5 * time.Second):
			t.Fatal("not on the stream")
		}
	}
	if raw, _ := json.Marshal(asked); asked.SessionID != f.chat || !strings.Contains(string(raw), r.Hash) {
		t.Fatalf("%s", raw)
	}
	if notices, _ := f.pages.NoticesAfter(0); len(notices) != 1 || notices[0].SessionID != f.chat || notices[0].Text != "Send an email?" {
		t.Fatalf("%+v", notices)
	}
	var waiting struct {
		Approvals []approvals.Request
		Questions []httpapi.ChatQuestion
		SignIns   []waitingSignIn
	}
	if err := json.Unmarshal([]byte(f.call(f.handler(), "GET", "/v1/waiting", "", 200)), &waiting); err != nil {
		t.Fatal(err)
	}
	if len(waiting.Approvals) != 1 || waiting.Approvals[0].ID != r.ID || waiting.Questions == nil ||
		len(waiting.SignIns) != 2 || waiting.SignIns[0].ID != "gmail" || waiting.SignIns[1].Kind != "server" || waiting.SignIns[1].ID != "notes" {
		t.Fatalf("%+v", waiting)
	}
	for range 2 {
		f.call(f.handler(), "POST", "/v1/approvals/"+r.ID, `{"allow":true,"hash":"`+r.Hash+`"}`, 200)
	}
	f.call(f.handler(), "POST", "/v1/approvals/"+r.ID, `{"allow":false,"hash":"`+r.Hash+`"}`, 409)
	waitBackground(t, func() bool { return strings.Contains(f.journal(), "Kami made it") })
	if f.made.Load() != 1 || f.state(r) != approvals.Done {
		t.Fatal(f.made.Load(), f.state(r))
	}
}

func TestATypedYesCountsOnlyWhenItCanMeanNothingElse(t *testing.T) {
	f := newDeskFixture(t, "Shall I?\n```replies\nSim\nNo\n```")
	first := f.ask("")
	f.say(uuid.NewString(), "yes")
	if f.state(first) != approvals.Waiting {
		t.Fatal("allowed although the setting is off")
	}
	waitBackground(t, func() bool { return strings.Contains(f.journal(), "turn/end") })
	if got := f.call(f.handler(), "PUT", "/v1/approvals/settings", `{"typedYes":true}`, 200); !strings.Contains(got, "true") {
		t.Fatal(got)
	}
	f.call(f.http, "POST", "/v1/sessions/"+f.chat+"/messages?id="+uuid.NewString()+"&from=card", `{"content":"sim"}`, 202)
	f.say(uuid.NewString(), "yes, but later")
	second := f.ask("")
	f.say(uuid.NewString(), "yes") // To which of the two?
	if f.state(first) != approvals.Waiting || f.state(second) != approvals.Waiting {
		t.Fatal(f.state(first), f.state(second))
	}
	if _, err := f.Answer(second.ID, second.Hash, false); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	f.say(id, "Yes.")
	waitBackground(t, func() bool { return f.state(first) == approvals.Done })
	time.Sleep(5 * time.Millisecond) // The next request comes later than the message.
	third := f.ask("")
	f.say(id, "Yes.") // The client repeats a message whose answer it did not get.
	if f.state(third) != approvals.Waiting || f.made.Load() != 1 {
		t.Fatal("a repeated message allowed a newer request")
	}
}

func TestTypedYesAllowsOneRequestAfterAYesButtonWasOffered(t *testing.T) {
	f := newDeskFixture(t, "Shall I?\n```replies\nyes\nNo\n```")
	f.say(uuid.NewString(), "Show me the options.")
	waitBackground(t, func() bool { return strings.Contains(f.journal(), "turn/end") })
	f.call(f.handler(), "PUT", "/v1/approvals/settings", `{"typedYes":true}`, 200)
	r := f.ask("")
	f.call(f.http, "POST", "/v1/sessions/"+f.chat+"/messages?id="+uuid.NewString()+"&from=card", `{"content":"yes"}`, 202)
	if f.state(r) != approvals.Waiting || f.made.Load() != 0 {
		t.Fatal("a card tap approved the request")
	}
	f.say(uuid.NewString(), "yes")
	waitBackground(t, func() bool { return f.state(r) == approvals.Done })
	if f.made.Load() != 1 {
		t.Fatalf("made %d changes, want 1", f.made.Load())
	}
}

func TestTypedAtUsesTheFirstReceiptOfTheMessage(t *testing.T) {
	events := []sessionformat.Event{
		{Type: "assistant/message", Time: 1000, Data: json.RawMessage(`{"message":{"id":"answer","content":[{"type":"text","text":"yes"}]}}`)},
		{Type: "agent/inbox/spliced", Time: 2000, Data: json.RawMessage(`{"inserted":[{"id":"other"},{"id":"owner"}]}`)},
		{Type: "agent/inbox/spliced", Time: 3000, Data: json.RawMessage(`{"inserted":[{"id":"owner"}]}`)},
	}
	if at, ok := typedAt(events, "owner"); !ok || !at.Equal(time.UnixMilli(2000)) {
		t.Fatalf("first receipt = %v, %v", at, ok)
	}
	for _, id := range []string{"answer", "missing"} {
		if at, ok := typedAt(events, id); ok || !at.IsZero() {
			t.Fatalf("%s has no owner receipt: %v, %v", id, at, ok)
		}
	}
}

func TestStoppingATurnWithdrawsOnlyWhatItAskedFor(t *testing.T) {
	f := newDeskFixture(t, "All right.")
	older, stopped := f.ask(turnTask(1)), f.ask(turnTask(2))
	end := func(reason string) []sessionformat.Event {
		return []sessionformat.Event{{Type: "turn/end", Data: json.RawMessage(`{"turn":2,"reason":` + reason + `}`)}}
	}
	for _, reason := range []string{`{"kind":"completed"}`, `{"kind":"aborted","reason":{"kind":"disposed"}}`} {
		f.withdrawStopped(f.chat, end(reason))
	}
	if f.state(stopped) != approvals.Waiting {
		t.Fatal("withdrawn without a stop")
	}
	f.withdrawStopped(f.chat, end(`{"kind":"aborted","reason":{"kind":"user"}}`))
	if f.state(stopped) != approvals.Refused || f.state(older) != approvals.Waiting {
		t.Fatal(f.state(stopped), f.state(older))
	}
	waitBackground(t, func() bool { return strings.Contains(f.journal(), "was withdrawn") })
	if strings.Contains(f.journal(), "turn/start") {
		t.Fatal("the stop started a turn")
	}
}

func TestDeletingAChatWithdrawsItsRequests(t *testing.T) {
	f := newDeskFixture(t, "All right.")
	r := f.ask("")
	f.call(f.http, "DELETE", "/v1/sessions/"+f.chat+"?stopActivity=true", "", 204)
	if f.state(r) != approvals.Refused {
		t.Fatal(f.state(r))
	}
	f.call(f.handler(), "POST", "/v1/approvals/"+r.ID, `{"allow":true,"hash":"`+r.Hash+`"}`, 409)
	if f.made.Load() != 0 {
		t.Fatal("made for a deleted chat")
	}
}

func TestEveryDocumentedApprovalRouteExists(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	handler, count := newDeskFixture(t, "All right.").handler(), 0
	for path, operations := range document.Paths {
		if path != waitingPath && !strings.HasPrefix(path, approvals.Path+"/") {
			continue
		}
		for method := range operations {
			if method == "parameters" {
				continue
			}
			count++
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, httptest.NewRequest(strings.ToUpper(method), strings.ReplaceAll(path, "{id}", "missing"), strings.NewReader(`{"allow":true,"hash":"x"}`)))
			// An unknown route answers in plain text.
			if out.Header().Get("Content-Type") != "application/json" {
				t.Errorf("%s %s is documented but not served", method, path)
			}
		}
	}
	if count != 4 {
		t.Errorf("the reference documents %d operations; the handler serves 4", count)
	}
}
