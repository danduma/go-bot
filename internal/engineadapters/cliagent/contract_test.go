package cliagent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
)

func nextTurn(text string) string {
	body := startTurn(text, endTurn)
	body = strings.ReplaceAll(body, `"id":3`, `"id":4`)
	body = strings.ReplaceAll(body, "$message", "$next")
	body = strings.ReplaceAll(body, "turn-one", "turn-two")
	return body
}
func TestRepeatedInputsHaveIndependentRunsAndKeepSession(t *testing.T) {
	text := renderText(input("same input"))
	path := fixture(t, startTurn(text, endTurn)+nextTurn(text))
	e, b := testEngine(t, t.TempDir(), path)
	s := newSession(t, e)
	first, err := s.Submit(t.Context(), input("same input"))
	if err != nil {
		t.Fatal(err)
	}
	await(t, s, first)
	resumed, err := e.Resume(t.Context(), s.Ref())
	if err != nil {
		t.Fatal(err)
	}
	second, err := resumed.Submit(t.Context(), input("same input"))
	if err != nil {
		t.Fatal(err)
	}
	await(t, resumed, second)
	if first.Handle == second.Handle {
		t.Fatal("input deduplicated")
	}
	b.mu.Lock()
	opened := b.opened
	b.mu.Unlock()
	if opened != 1 {
		t.Fatalf("opened %d processes instead of keeping session", opened)
	}
}
func TestStandingContextChangesOnlyPrefixNextInput(t *testing.T) {
	in := input("work")
	first := renderText(in)
	second := "Updated instructions from Kami:\nSecond\n\n" + first
	path := fixture(t, startTurn(first, endTurn)+nextTurn(second))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), `"sandbox":"danger-full-access"`, `"sandbox":"danger-full-access","developerInstructions":"First"`, 1))
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	e, _ := testEngine(t, t.TempDir(), path)
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Workspace: t.TempDir(), Context: enginebridge.SessionContext{Text: "First"}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Submit(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	await(t, s, r)
	if err = s.UpdateContext(t.Context(), enginebridge.SessionContext{Text: "Second"}); err != nil {
		t.Fatal(err)
	}
	r, err = s.Submit(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	await(t, s, r)
	raw := s.(*session)
	raw.mu.Lock()
	defer raw.mu.Unlock()
	if raw.data.ContextPending {
		t.Fatal("updated instructions were not consumed")
	}
}
func TestFailureCodesAndExplicitQuotaAccountNeverMove(t *testing.T) {
	for _, tc := range []struct{ vendor, code string }{
		{"unauthorized", driver.SignInNeeded}, {"usageLimitExceeded", driver.QuotaUsedUp},
		{"rateLimitExceeded", driver.RateLimited}, {"modelNotFound", driver.ModelUnavailable},
		{"contextWindowExceeded", driver.ContextFull}, {"httpConnectionFailed", driver.NetworkDown},
		{"serverOverloaded", driver.Unavailable}, {"other", driver.ExecutionFailed},
	} {
		t.Run(tc.code, func(t *testing.T) {
			tail := fmt.Sprintf(`{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-one","status":"failed","error":{"message":"Vendor reason","codexErrorInfo":%q}}}}}
`, tc.vendor)
			e, b := testEngine(t, t.TempDir(), fixture(t, startTurn(renderText(input("work")), tail)))
			s, err := e.Create(t.Context(), enginebridge.SessionOptions{Workspace: t.TempDir(), Agent: enginebridge.AgentChoice{Account: "first"}})
			if err != nil {
				t.Fatal(err)
			}
			r, err := s.Submit(t.Context(), input("work"))
			if err != nil {
				t.Fatal(err)
			}
			st := await(t, s, r)
			if st.Execution != "failed" || st.Failure == nil || st.Failure.Code != tc.code || st.Failure.Rejected {
				t.Fatal(st)
			}
			b.mu.Lock()
			opened := b.opened
			b.mu.Unlock()
			if opened != 1 {
				t.Fatalf("explicit account moved: %d opens", opened)
			}
		})
	}
}
func TestAdmittedOpenFailureIsTerminalNotRejected(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	s := newSession(t, e)
	r, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	state := await(t, s, r)
	if state.Execution != "failed" || state.Failure == nil || state.Failure.Rejected {
		t.Fatal(state)
	}
}
func TestShutdownLeavesTurnForHistoryRecovery(t *testing.T) {
	// The fixture waits for an interrupt. Killing its enclosing engine must keep
	// the accepted run distinct from a user-requested cancellation.
	tail := `{"in":{"id":4,"jsonrpc":"2.0","method":"turn/interrupt","params":"$_"}}
{"out":{"id":4,"result":{}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-one","status":"interrupted"}}}}
`
	e, _ := testEngine(t, t.TempDir(), fixture(t, startTurn(renderText(input("work")), tail)))
	s := newSession(t, e)
	r, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	waitApplied(t, s, r)
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw := s.(*session)
	raw.mu.Lock()
	defer raw.mu.Unlock()
	run, _ := raw.find(r)
	if run.Cancelled || run.State.Execution == "cancelled" || !raw.data.Shutdown {
		t.Fatal(run.State)
	}
}
func TestDeleteScopeStopsProcessAndPreservesWorkspace(t *testing.T) {
	tail := `{"in":{"id":4,"jsonrpc":"2.0","method":"turn/interrupt","params":"$_"}}
{"out":{"id":4,"result":{}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-one","status":"interrupted"}}}}
`
	e, _ := testEngine(t, t.TempDir(), fixture(t, startTurn(renderText(input("work")), tail)))
	s := newSession(t, e)
	workspace := s.(*session).data.Options.Workspace
	marker := filepath.Join(workspace, "saved.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	waitApplied(t, s, r)
	if err = e.DeleteScope(t.Context(), "application:one"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(s.(*session).folder()); !os.IsNotExist(err) {
		t.Fatal("session folder retained", err)
	}
	if _, err = os.Stat(marker); err != nil {
		t.Fatal("workspace removed", err)
	}
	e.poolMu.Lock()
	count := len(e.pool)
	e.poolMu.Unlock()
	if count != 0 {
		t.Fatal("process retained", count)
	}
}
func TestCompletionNoticeRetriesWithSameID(t *testing.T) {
	e, _ := testEngine(t, t.TempDir(), fixture(t, startTurn(renderText(input("work")), endTurn)))
	var attempts []string
	// Set before creating a session, so the callback is immutable while running.
	e.Notify = func(_ context.Context, n Notice) error {
		attempts = append(attempts, n.ID)
		if len(attempts) == 1 {
			return fmt.Errorf("parent unavailable")
		}
		return nil
	}
	s := newSession(t, e)
	r, err := s.Submit(t.Context(), input("work"))
	if err != nil {
		t.Fatal(err)
	}
	await(t, s, r)
	raw := s.(*session)
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		raw.mu.Lock()
		pending := len(raw.data.Notices) > 0 && !raw.data.Notices[0].Accepted
		raw.mu.Unlock()
		if pending {
			break
		}
		time.Sleep(time.Millisecond)
	}
	raw.nudge()
	until = time.Now().Add(time.Second)
	for time.Now().Before(until) {
		raw.mu.Lock()
		accepted := len(raw.data.Notices) > 0 && raw.data.Notices[0].Accepted
		raw.mu.Unlock()
		if accepted {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err = e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 2 || attempts[0] != attempts[1] {
		t.Fatal(attempts)
	}
}

func TestQuotaHandoverKeepsRunAndFolderAndOnlyPublishesFinalResult(t *testing.T) {
	tail := `{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-one","status":"failed","error":{"message":"Quota exhausted","codexErrorInfo":"usageLimitExceeded"}}}}}
`
	e, b := testEngine(t, t.TempDir(), fixture(t, startTurn(renderText(input("original task")), tail)), fixture(t, startTurn("$_", endTurn)))
	s := newSession(t, e)
	ref, err := s.Submit(t.Context(), input("original task"))
	if err != nil {
		t.Fatal(err)
	}
	if st := await(t, s, ref); st.Execution != "completed" {
		t.Fatal(st)
	}
	b.mu.Lock()
	choices := append([]cliagents.Request{}, b.choices...)
	opened := b.opened
	b.mu.Unlock()
	if opened != 2 || len(choices) != 2 || len(choices[1].Tried) != 1 || choices[1].Tried[0] != "first" {
		t.Fatal(opened, choices)
	}
	raw := s.(*session)
	raw.mu.Lock()
	defer raw.mu.Unlock()
	if raw.data.Picked.Account.ID != "second" || len(raw.data.Notices) != 1 || raw.data.Notices[0].Notice.Failure != nil {
		t.Fatal(raw.data.Notices)
	}
	r, _ := raw.find(ref)
	if !strings.Contains(r.Message.Text, "original task") || !strings.Contains(r.Message.Text, "Earlier file changes are already in the folder") {
		t.Fatal(r.Message.Text)
	}
}

func TestBridgeAdvertisesToolQuestionsAndBoundaries(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	d := e.Describe()
	if d.ID != "cli" || d.Features.Interactions || !d.Features.BoundaryDelivery || !d.Features.Resources {
		t.Fatal(d)
	}
}
