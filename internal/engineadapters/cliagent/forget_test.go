package cliagent

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents"
)

const marker = "Zebra Street 9"

func holdsMarker(text string) bool { return strings.Contains(text, marker) }

func journalOf(t *testing.T, s enginebridge.Session) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.(*session).folder(), "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// anyTurn accepts whatever message comes. The tests read what was sent from the run.
func anyTurn(tail string) string { return startTurn("$_", tail) }

func sentText(t *testing.T, s enginebridge.Session, r enginebridge.RunRef) string {
	t.Helper()
	raw := s.(*session)
	raw.mu.Lock()
	defer raw.mu.Unlock()
	found, err := raw.find(r)
	if err != nil {
		t.Fatal(err)
	}
	return found.Message.Text
}

func eventually(t *testing.T, what string, happened func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !happened(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

func (b *fixtureBackend) deleted() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.forgotten)
}

func TestForgettingStartsANewConversationWithoutTheFact(t *testing.T) {
	ask := "Plan the move. I lived at " + marker + ". Keep it under 500 euros."
	e, b := testEngine(t, t.TempDir(), fixture(t, anyTurn(strings.ReplaceAll(endTurn, "Done.", "Noted "+marker+". The van is booked."))), fixture(t, anyTurn(endTurn)))
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Scope: "application:one", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	other := newSession(t, e)
	first, err := s.Submit(t.Context(), input(ask))
	if err != nil {
		t.Fatal(err)
	}
	await(t, s, first)

	before := journalOf(t, s)
	found, err := e.MatchSessions(t.Context(), holdsMarker)
	if err != nil || !slices.Equal(found, []string{s.Ref().Handle}) {
		t.Fatal(found, err)
	}
	if journalOf(t, s) != before {
		t.Fatal("looking changed the journal")
	}
	untouched := journalOf(t, other)
	removed, pending, err := e.ForgetSessions(t.Context(), append(found, "unknown"), holdsMarker)
	if err != nil || len(pending) != 0 || !slices.Equal(removed, found) {
		t.Fatal(removed, pending, err)
	}
	if got := b.deleted(); !slices.Equal(got, []string{"first/fixture"}) {
		t.Fatalf("deleted conversations: %v", got)
	}
	if strings.Contains(journalOf(t, s), marker) {
		t.Fatal("the journal still has the fact")
	}
	if journalOf(t, other) != untouched {
		t.Fatal("another task was changed")
	}
	if again, err := e.MatchSessions(t.Context(), holdsMarker); err != nil || len(again) != 0 {
		t.Fatal(again, err)
	}
	out, err := s.Result(t.Context(), first)
	if err != nil || !strings.Contains(out.Content[0].Text, "The van is booked.") || strings.Contains(out.Content[0].Text, marker) {
		t.Fatal(out, err)
	}

	// The second recording accepts only thread/start, so resuming would fail.
	next, err := s.Submit(t.Context(), input("Go on."))
	if err != nil {
		t.Fatal(err)
	}
	if st := await(t, s, next); st.Execution != "completed" {
		t.Fatal(st)
	}
	text := sentText(t, s, next)
	for _, want := range []string{"Plan the move.", "Keep it under 500 euros.", "The van is booked.", "Go on."} {
		if !strings.Contains(text, want) {
			t.Fatalf("the handover lost %q: %s", want, text)
		}
	}
	if strings.Contains(text, marker) {
		t.Fatalf("the handover has the fact: %s", text)
	}
}

func TestForgettingLetsAnAnswerEndAndCutsIt(t *testing.T) {
	late := strings.Replace(strings.ReplaceAll(endTurn, "Done.", "You lived at "+marker+". All packed."), `{"out"`, `{"after":500,"out"`, 1)
	e, b := testEngine(t, t.TempDir(), fixture(t, anyTurn(late)))
	s := newSession(t, e)
	r, err := s.Submit(t.Context(), input("Where did I live? Near "+marker+"?"))
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the turn begins", func() bool {
		st, _ := s.Inspect(t.Context(), r)
		return st.Context == "applied"
	})
	removed, pending, err := e.ForgetSessions(t.Context(), []string{s.Ref().Handle}, holdsMarker)
	if err != nil || len(removed) != 0 || len(pending) != 1 {
		t.Fatal(removed, pending, err)
	}
	if len(b.deleted()) != 0 {
		t.Fatal("deleted while the CLI had it open")
	}
	if st := await(t, s, r); st.Execution != "completed" {
		t.Fatal(st)
	}
	out, err := s.Result(t.Context(), r)
	if err != nil || !strings.Contains(out.Content[0].Text, "All packed.") || strings.Contains(out.Content[0].Text, marker) {
		t.Fatal(out, err)
	}
	eventually(t, "the conversation is deleted", func() bool { return slices.Equal(b.deleted(), []string{"first/fixture"}) })
	if strings.Contains(journalOf(t, s), marker) {
		t.Fatal("the late answer is in the journal")
	}
}

func TestForgettingStopsATurnAtItsNextToolAndGoesOn(t *testing.T) {
	tool := `{"after":500,"out":{"method":"item/started","params":{"threadId":"fixture","turnId":"turn-one","item":{"id":"tool","type":"commandExecution","command":"sleep 100"}}}}
{"in":"$_"}
`
	e, b := testEngine(t, t.TempDir(), fixture(t, anyTurn(tool)), fixture(t, anyTurn(endTurn)))
	s := newSession(t, e)
	r, err := s.Submit(t.Context(), input("Send boxes to the new flat. "+marker+" is empty."))
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the turn begins", func() bool {
		st, _ := s.Inspect(t.Context(), r)
		return st.Context == "applied"
	})
	if _, pending, err := e.ForgetSessions(t.Context(), []string{s.Ref().Handle}, holdsMarker); err != nil || len(pending) != 1 {
		t.Fatal(pending, err)
	}
	if st := await(t, s, r); st.Execution != "completed" {
		t.Fatal(st)
	}
	text := sentText(t, s, r)
	if strings.Contains(text, marker) || !strings.Contains(text, "Send boxes to the new flat.") {
		t.Fatal(text)
	}
	eventually(t, "the conversation is deleted", func() bool { return slices.Equal(b.deleted(), []string{"first/fixture"}) })
}

// The Host stops while the turn goes on. Afterwards nothing may resume the conversation.
func TestForgettingSurvivesARestart(t *testing.T) {
	root := t.TempDir()
	e, _ := testEngine(t, root)
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("Pack. "+marker+" is the old flat."))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	s.data.Picked = &cliagents.Picked{Account: cliagents.Account{ID: "first", CLI: cliagents.Codex, Enabled: true}}
	s.data.SessionID = "fixture"
	s.keep("fixture")
	s.data.Transcript = []string{"User: " + r.Message.Text}
	r.Sent, r.Turn, r.State.Execution, s.turnLive = true, "turn-one", "running", true
	s.mu.Unlock()
	if _, pending, err := e.ForgetSessions(t.Context(), []string{s.ref.Handle}, holdsMarker); err != nil || len(pending) != 1 {
		t.Fatal(pending, err)
	}
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(journalOf(t, s), marker) {
		t.Fatal("the journal still has the fact")
	}
	restarted, b := testEngine(t, root, fixture(t, anyTurn(endTurn)))
	resumed, err := restarted.Resume(t.Context(), s.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if st := await(t, resumed, ref); st.Execution != "completed" {
		t.Fatal(st)
	}
	if text := sentText(t, resumed, ref); strings.Contains(text, marker) || !strings.Contains(text, "Pack.") {
		t.Fatal(text)
	}
	eventually(t, "the conversation is deleted", func() bool { return slices.Equal(b.deleted(), []string{"first/fixture"}) })
}

func TestACopyThatCannotBeDeletedIsTriedAgain(t *testing.T) {
	root := t.TempDir()
	e, b := testEngine(t, root, fixture(t, anyTurn(endTurn)))
	b.keeps = errors.New("the disk is busy")
	s := newSession(t, e)
	r, err := s.Submit(t.Context(), input(marker))
	if err != nil {
		t.Fatal(err)
	}
	await(t, s, r)
	removed, pending, err := e.ForgetSessions(t.Context(), []string{s.Ref().Handle}, holdsMarker)
	if err == nil || len(removed) != 0 || len(pending) != 1 {
		t.Fatal(removed, pending, err)
	}
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	restarted, b := testEngine(t, root)
	eventually(t, "the conversation is deleted", func() bool { return slices.Equal(b.deleted(), []string{"first/fixture"}) })
	resumed, err := restarted.Resume(t.Context(), s.Ref())
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is off the list", func() bool {
		raw := resumed.(*session)
		raw.mu.Lock()
		defer raw.mu.Unlock()
		return len(raw.data.Dispose) == 0
	})
}

func TestForgettingKeepsAnOpenQuestionAndUsesItsAnswer(t *testing.T) {
	e, _ := testEngine(t, t.TempDir(), fixture(t, anyTurn(endTurn)))
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("Move my things from "+marker+"\nBook a van."))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	r, _ := s.find(ref)
	s.data.Picked = &cliagents.Picked{Account: cliagents.Account{ID: "first", CLI: cliagents.Codex, Enabled: true}}
	s.data.SessionID = "fixture"
	s.keep("fixture")
	s.data.Transcript = []string{"User: " + r.Message.Text}
	r.Sent, r.Turn, r.State.Execution, r.State.Context = true, "turn-old", "waiting", "applied"
	s.data.Questions = map[string]enginebridge.Interaction{"q1": {ID: "q1", Kind: "question", Title: "Which day suits you?"}}
	s.release()
	s.mu.Unlock()
	if removed, pending, err := e.ForgetSessions(t.Context(), []string{s.ref.Handle}, holdsMarker); err != nil || len(removed) != 1 {
		t.Fatal(removed, pending, err)
	}
	open, err := e.Questions(t.Context(), ref)
	if err != nil || len(open) != 1 {
		t.Fatal(open, err)
	}
	if st, _ := s.Inspect(t.Context(), ref); st.Execution != "waiting" {
		t.Fatal(st)
	}
	e.mu.Lock()
	e.pause = false
	e.mu.Unlock()
	if err := e.AnswerQuestion(t.Context(), ref, enginebridge.InteractionAnswer{ID: "q1", Answers: map[string][]string{"q1": {"Friday"}}}); err != nil {
		t.Fatal(err)
	}
	if st := await(t, s, ref); st.Execution != "completed" {
		t.Fatal(st)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sent := s.data.Runs[len(s.data.Runs)-1].Message.Text
	for _, want := range []string{"Book a van.", "Which day suits you?", "Friday"} {
		if !strings.Contains(sent, want) {
			t.Fatalf("the handover lost %q: %s", want, sent)
		}
	}
	if strings.Contains(sent, marker) {
		t.Fatal(sent)
	}
}

func TestForgettingFindsWhatKamisToolsReturned(t *testing.T) {
	e, _ := testEngine(t, t.TempDir())
	e.pause = true
	s := newSession(t, e).(*session)
	e.ToolReturned(s.data.Token, strings.Repeat("Notes. ", 200)+marker)
	files := filepath.Join(s.folder(), "files")
	if err := os.MkdirAll(files, 0700); err != nil {
		t.Fatal(err)
	}
	result, attachment := filepath.Join(files, "tool-output-1.txt"), filepath.Join(files, "letter.txt")
	for _, path := range []string{result, attachment} {
		if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
			t.Fatal(err)
		}
	}
	found, err := e.MatchSessions(t.Context(), holdsMarker)
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	if removed, _, err := e.ForgetSessions(t.Context(), found, holdsMarker); err != nil || len(removed) != 1 {
		t.Fatal(removed, err)
	}
	if strings.Contains(journalOf(t, s), marker) {
		t.Fatal("the journal still has the tool result")
	}
	if _, err := os.Stat(result); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the saved result is still there")
	}
	if _, err := os.Stat(attachment); err != nil {
		t.Fatal("the owner's attachment has gone")
	}
}

func TestCutText(t *testing.T) {
	const note = "[Removed at the owner's request]"
	for _, tc := range []struct{ text, want string }{
		{"Nothing here.", "Nothing here."},
		{"One. At " + marker + ". Three.", "One. " + note + " Three."},
		{"- a\n- " + marker + "\n- c\n", "- a\n" + note + "\n- c\n"},
		{marker + ". " + marker + "!\nEnd.", note + " End."},
	} {
		if got := cutText(tc.text, holdsMarker); got != tc.want {
			t.Errorf("%q became %q, not %q", tc.text, got, tc.want)
		}
	}
	wrapped := func(text string) bool { return strings.Contains(strings.Join(strings.Fields(text), " "), marker) }
	if got := cutText("I left Zebra\nStreet 9 in May.", wrapped); got != note {
		t.Errorf("a phrase over two lines left %q", got)
	}
}
