package cliagent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

type fixtureBackend struct {
	t                 *testing.T
	mu                sync.Mutex
	recordings        []string
	opened, completed int
	choices           []cliagents.Request
	forgotten         []string // conversations that were deleted
	keeps             error    // why they cannot be
}

func (b *fixtureBackend) Pick(_ context.Context, r cliagents.Request) (cliagents.Picked, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.choices = append(b.choices, r)
	id := "first"
	if len(r.Tried) > 0 {
		id = "second"
	}
	return cliagents.Picked{Account: cliagents.Account{ID: id, CLI: cliagents.Codex, Enabled: true}}, nil
}
func (b *fixtureBackend) Open(ctx context.Context, o cliagents.OpenSession) (*cliagents.Connection, error) {
	b.mu.Lock()
	index := b.opened
	b.opened++
	b.mu.Unlock()
	if index >= len(b.recordings) {
		return nil, fmt.Errorf("unexpected open %d", index)
	}
	env := clifixture.Environment(b.t, b.recordings[index])
	conn, err := (driver.Codex{}).Open(ctx, driver.Options{SessionID: o.SessionID, Workspace: o.Workspace, Context: o.Context, Process: func(context.Context) (driver.Lease, error) { return driver.Lease{Environment: env}, nil }})
	if err != nil {
		return nil, err
	}
	return &cliagents.Connection{Conn: conn, Completed: func() error { b.mu.Lock(); b.completed++; b.mu.Unlock(); return nil }}, nil
}
func (*fixtureBackend) Observe(string, driver.Event)     {}
func (*fixtureBackend) RanOut(string, string, time.Time) {}
func (b *fixtureBackend) Forget(_ context.Context, account, sessionID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.forgotten = append(b.forgotten, account+"/"+sessionID)
	return b.keeps
}
func (*fixtureBackend) Activity() (bool, time.Time) { return false, time.Time{} }

func input(text string) enginebridge.Input {
	return enginebridge.Input{Observations: []enginebridge.Observation{{SourceRef: "message", Author: enginebridge.Author{Kind: "user", Label: "User"}, Content: []enginebridge.ContentBlock{{Type: "text", Text: text}}}}}
}
func fixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cli.jsonl")
	data, err := os.ReadFile("testdata/open.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(data, []byte(body)...), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func startTurn(text, tail string) string {
	return fmt.Sprintf(`{"in":{"id":3,"jsonrpc":"2.0","method":"turn/start","params":{"clientUserMessageId":"$message","input":[{"type":"text","text":%q,"text_elements":[]}],"threadId":"fixture"}}}
{"out":{"id":3,"result":{"turn":{"id":"turn-one"}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"turn-one"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-one","item":{"type":"userMessage","id":"user-one","clientId":"$message"}}}}
%s`, text, tail)
}

const endTurn = `{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-one","item":{"type":"agentMessage","id":"answer","text":"Done."}}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-one","status":"completed"}}}}
`

func testEngine(t *testing.T, root string, paths ...string) (*Engine, *fixtureBackend) {
	t.Helper()
	backend := &fixtureBackend{t: t, recordings: paths}
	e, err := Open(t.Context(), Options{Root: root, Backend: backend})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return e, backend
}
func await(t *testing.T, s enginebridge.Session, r enginebridge.RunRef) enginebridge.RunState {
	t.Helper()
	return awaitFor(t, s, r, 5*time.Second)
}
func awaitFor(t *testing.T, s enginebridge.Session, r enginebridge.RunRef, limit time.Duration) enginebridge.RunState {
	t.Helper()
	deadline := time.After(limit)
	for {
		st, err := s.Inspect(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		if st.Terminal() {
			return st
		}
		select {
		case <-deadline:
			t.Fatalf("run did not settle: %+v", st)
		case <-time.After(time.Millisecond):
		}
	}
}
func newSession(t *testing.T, e *Engine) enginebridge.Session {
	t.Helper()
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "application:one", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestContractResultSurvivesRestartAndCompletesVersion(t *testing.T) {
	root := t.TempDir()
	text := renderText(input("hello"))
	e, b := testEngine(t, root, fixture(t, startTurn(text, endTurn)))
	s := newSession(t, e)
	r, err := s.Submit(t.Context(), input("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if st := await(t, s, r); st.Execution != "completed" {
		t.Fatal(st)
	}
	out, err := s.Result(t.Context(), r)
	if err != nil || out.ID != "turn-one" || out.Content[0].Text != "Done." {
		t.Fatal(out, err)
	}
	b.mu.Lock()
	completed := b.completed
	b.mu.Unlock()
	if completed != 1 {
		t.Fatal(completed)
	}
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	restarted, _ := testEngine(t, root)
	resumed, err := restarted.Resume(t.Context(), s.Ref())
	if err != nil {
		t.Fatal(err)
	}
	after, err := resumed.Result(t.Context(), r)
	if err != nil || after.ID != out.ID || after.Content[0].Text != out.Content[0].Text {
		t.Fatal(after, err)
	}
}
func TestCancelDeliveryOnlyBeforeSendAndDeleteScope(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e)
	d, err := s.(enginebridge.BoundarySession).Deliver(t.Context(), input("queued"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.(enginebridge.BoundarySession).CancelDelivery(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	st, err := s.(enginebridge.BoundarySession).InspectDelivery(t.Context(), d)
	if err != nil || st.Execution != "cancelled" {
		t.Fatal(st, err)
	}
	other, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "application:two"})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.DeleteScope(t.Context(), "application:one"); err != nil {
		t.Fatal(err)
	}
	if _, err = e.Resume(t.Context(), s.Ref()); enginebridge.Code(err) != "session_unavailable" {
		t.Fatal(err)
	}
	if _, err = e.Resume(t.Context(), other.Ref()); err != nil {
		t.Fatal(err)
	}
}
func TestToolOnlyTurnHasNonemptyResult(t *testing.T) {
	tail := `{"out":{"method":"item/started","params":{"threadId":"fixture","turnId":"turn-one","item":{"id":"tool","type":"commandExecution","command":"pwd"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-one","item":{"id":"tool","type":"commandExecution","command":"pwd","aggregatedOutput":"/work","status":"completed"}}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-one","status":"completed"}}}}
`
	e, _ := testEngine(t, t.TempDir(), fixture(t, startTurn(renderText(input("check")), tail)))
	s := newSession(t, e)
	r, err := s.Submit(t.Context(), input("check"))
	if err != nil {
		t.Fatal(err)
	}
	await(t, s, r)
	out, err := s.Result(t.Context(), r)
	if err != nil || len(out.Content) == 0 || !strings.Contains(out.Content[0].Text, "shell") {
		t.Fatal(out, err)
	}
}
func TestAdmissionFailureIsRejected(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	s := newSession(t, e)
	_, err := s.Submit(t.Context(), enginebridge.Input{Observations: []enginebridge.Observation{{Content: []enginebridge.ContentBlock{{Type: "image"}}}}})
	if f := enginebridge.Failure(err, "", ""); !f.Rejected {
		t.Fatal(err)
	}
}
