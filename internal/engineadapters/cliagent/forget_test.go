package cliagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kami/enginebridge"
	"kami/internal/cliagents"
	"kami/internal/cliagents/driver"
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

// gate is a step at which a recording waits, and what lets it go on.
func gate(t *testing.T) (step string, open func()) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "go-on")
	return fmt.Sprintf(`{"until":%q}`+"\n", path), func() {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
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
	until, goOn := gate(t)
	late := until + strings.ReplaceAll(endTurn, "Done.", "You lived at "+marker+". All packed.")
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
	goOn()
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

// The next tool's text is cut in the middle of the fact, which only its whole text shows.
func TestForgettingStopsATurnAtItsNextToolAndGoesOn(t *testing.T) {
	command := "echo " + strings.Repeat("x", 480) + ". echo " + marker
	for name, test := range map[string]struct {
		interrupt string
		limit     time.Duration
	}{
		// What Codex does. It ends when its input is closed.
		"interrupted": {`{"in":{"id":4,"jsonrpc":"2.0","method":"turn/interrupt","params":"$_"}}
{"out":{"id":4,"result":{}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn-one","status":"interrupted"}}}}
`, 5 * time.Second},
		// One that does nothing about it is ended after the driver's five seconds.
		"stuck": {`{"in":"$_"}
`, 20 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			until, goOn := gate(t)
			tool := until + fmt.Sprintf(`{"out":{"method":"item/started","params":{"threadId":"fixture","turnId":"turn-one","item":{"id":"tool","type":"commandExecution","command":%q}}}}
`, command) + test.interrupt
			e, b := testEngine(t, t.TempDir(), fixture(t, anyTurn(tool)), fixture(t, anyTurn(endTurn)))
			s := newSession(t, e)
			r, err := s.Submit(t.Context(), input("Send boxes to the new flat. "+marker+" is empty."))
			if err != nil {
				t.Fatal(err)
			}
			waitApplied(t, s, r)
			if _, pending, err := e.ForgetSessions(t.Context(), []string{s.Ref().Handle}, holdsMarker); err != nil || len(pending) != 1 {
				t.Fatal(pending, err)
			}
			goOn()
			if st := awaitFor(t, s, r, test.limit); st.Execution != "completed" {
				t.Fatal(st)
			}
			text := sentText(t, s, r)
			if strings.Contains(text, "Zebra") || !strings.Contains(text, "Send boxes to the new flat.") || !strings.Contains(text, "Tool: shell echo xxx") {
				t.Fatal(text)
			}
			if strings.Contains(journalOf(t, s), "Zebra") {
				t.Fatal("the journal has the fact")
			}
			eventually(t, "the conversation is deleted", func() bool { return slices.Equal(b.deleted(), []string{"first/fixture"}) })
		})
	}
}

// Kami shows the first 500 bytes of what a CLI's own tools did. Its conversation has it all.
func TestForgettingFindsLongToolTexts(t *testing.T) {
	item := func(id, command, output string) string {
		return fmt.Sprintf(`{"out":{"method":"item/started","params":{"threadId":"fixture","turnId":"turn-one","item":{"id":%[1]q,"type":"commandExecution","command":%[2]q}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn-one","item":{"id":%[1]q,"type":"commandExecution","command":%[2]q,"aggregatedOutput":%[3]q,"status":"completed"}}}}
`, id, command, output)
	}
	// The marker begins at this byte, after a sentence of its own.
	at := func(offset int) string { return "First. " + strings.Repeat("x", offset-9) + ". " + marker + ". Last." }
	for name, tool := range map[string]string{
		"output, after the limit":     item("tool", "cat notes.md", at(5000)),
		"output, across the limit":    item("tool", "cat notes.md", at(495)),
		"output, from the limit on":   item("tool", "cat notes.md", at(500)),
		"command, after the limit":    item("tool", at(5000), "done"),
		"command, across the limit":   item("tool", at(495), "done"),
		"command, up to the limit":    item("tool", at(500-len(marker)), "done"),
		"the same command, two times": item("tool", at(495), "done") + item("again", at(495), "done"),
	} {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, restart %v", name, restart), func(t *testing.T) {
				root := t.TempDir()
				// The turn says nothing, so that its result is the list of its tools.
				_, end, _ := strings.Cut(endTurn, "\n")
				e, b := testEngine(t, root, fixture(t, anyTurn(tool+end)), fixture(t, anyTurn(endTurn)))
				s := newSession(t, e)
				first, err := s.Submit(t.Context(), input("Read my notes."))
				if err != nil {
					t.Fatal(err)
				}
				await(t, s, first)
				if restart {
					if err := e.Close(t.Context()); err != nil {
						t.Fatal(err)
					}
					e, b = testEngine(t, root, fixture(t, anyTurn(endTurn)))
					if s, err = e.Resume(t.Context(), s.Ref()); err != nil {
						t.Fatal(err)
					}
				}
				found, err := e.MatchSessions(t.Context(), holdsMarker)
				if err != nil || !slices.Equal(found, []string{s.Ref().Handle}) {
					t.Fatal(found, err)
				}
				if removed, _, err := e.ForgetSessions(t.Context(), found, holdsMarker); err != nil || !slices.Equal(removed, found) {
					t.Fatal(removed, err)
				}
				if got := b.deleted(); !slices.Equal(got, []string{"first/fixture"}) {
					t.Fatalf("deleted conversations: %v", got)
				}
				out, err := s.Result(t.Context(), first)
				if err != nil || strings.Contains(out.Content[0].Text, "Zebra") || !strings.Contains(out.Content[0].Text, "shell: ") {
					t.Fatal(out, err)
				}
				next, err := s.Submit(t.Context(), input("Go on."))
				if err != nil {
					t.Fatal(err)
				}
				if st := await(t, s, next); st.Execution != "completed" {
					t.Fatal(st)
				}
				text := sentText(t, s, next)
				if strings.Contains(text, "Zebra") || !strings.Contains(text, "Read my notes.") || !strings.Contains(text, "Tool: shell ") {
					t.Fatal(text)
				}
				if strings.Contains(journalOf(t, s), "Zebra") {
					t.Fatal("the journal has the start of the fact")
				}
			})
		}
	}
}

func TestCutEnd(t *testing.T) {
	const note = "[Removed at the owner's request]"
	for _, tc := range []struct{ text, whole, want string }{
		{"Short " + marker, "", "Short " + marker},         // The ordinary cut deals with it.
		{"One. Zeb…", "One. Zebra Crossing.", "One. Zeb…"}, // Something else.
		{"One. Zeb…", "One. " + marker + ". Two.", "One. " + note},
		{"One. Two…", "One. Two. " + marker, "One. Two…"}, // It is not in the shortened text.
		{"I wait…", "I wait…\n" + marker, "I wait…"},      // It is not shortened.
		{"Zeb…", marker, note},
	} {
		if got := cutEnd(driver.Event{Text: tc.text, Whole: tc.whole}, holdsMarker); got != tc.want {
			t.Errorf("%q became %q, not %q", tc.text, got, tc.want)
		}
	}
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

// waitForOwner stages a task whose turn has ended with a question to the owner.
func waitForOwner(t *testing.T, e *Engine) (*session, enginebridge.RunRef) {
	t.Helper()
	e.pause = true
	s := newSession(t, e).(*session)
	ref, err := s.Submit(t.Context(), input("Move my things from "+marker+"\nBook a van."))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, _ := s.find(ref)
	s.data.Picked = &cliagents.Picked{Account: cliagents.Account{ID: "first", CLI: cliagents.Codex, Enabled: true}}
	s.data.SessionID = "fixture"
	s.keep("fixture")
	s.data.Transcript = []string{"User: " + r.Message.Text}
	r.Sent, r.Turn, r.State.Execution, r.State.Context = true, "turn-old", "waiting", "applied"
	s.data.Questions = map[string]enginebridge.Interaction{"q1": {ID: "q1", Kind: "question", Title: "Which day suits you?"}}
	s.release()
	return s, ref
}

var friday = enginebridge.InteractionAnswer{ID: "q1", Answers: map[string][]string{"q1": {"Friday"}}}

// checkAnswerHandover looks at the message that carried the answer to the new conversation.
func checkAnswerHandover(t *testing.T, s *session) {
	t.Helper()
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

func TestForgettingKeepsAnOpenQuestionAndUsesItsAnswer(t *testing.T) {
	e, _ := testEngine(t, t.TempDir(), fixture(t, anyTurn(endTurn)))
	s, ref := waitForOwner(t, e)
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
	if err := e.AnswerQuestion(t.Context(), ref, friday); err != nil {
		t.Fatal(err)
	}
	if st := await(t, s, ref); st.Execution != "completed" {
		t.Fatal(st)
	}
	checkAnswerHandover(t, s)
}

// The Host restarts after the old conversation was left. Only the owner's answer may
// begin the new one, whenever the restart comes.
func TestForgettingKeepsAnOpenQuestionAcrossRestarts(t *testing.T) {
	for _, stopped := range []string{"before the answer", "after the answer", "after the handover"} {
		t.Run(stopped, func(t *testing.T) {
			root := t.TempDir()
			e, _ := testEngine(t, root)
			s, ref := waitForOwner(t, e)
			if removed, pending, err := e.ForgetSessions(t.Context(), []string{s.ref.Handle}, holdsMarker); err != nil || len(removed) != 1 {
				t.Fatal(removed, pending, err)
			}
			answered := stopped != "before the answer"
			if answered {
				if err := e.AnswerQuestion(t.Context(), ref, friday); err != nil {
					t.Fatal(err)
				}
			}
			if stopped == "after the handover" { // Its row is saved before the CLI is opened.
				s.mu.Lock()
				s.data.Handover = false
				s.handover(s.data.Runs[1], afterForgetting)
				err := s.save("forgotten.handover", true)
				s.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			}
			var b *fixtureBackend
			for restart := 1; restart <= 2; restart++ {
				if err := e.Close(t.Context()); err != nil {
					t.Fatal(err)
				}
				e, b = testEngine(t, root, fixture(t, anyTurn(endTurn)))
				raw, err := e.Resume(t.Context(), ref.Session)
				if err != nil {
					t.Fatal(err)
				}
				s = raw.(*session)
				if answered {
					break // It goes on by itself.
				}
				s.mu.Lock()
				r, _ := s.find(ref)
				b.mu.Lock()
				if s.recover || b.opened != 0 || r.State.Execution != "waiting" || len(s.data.Questions) != 1 || len(s.data.Runs) != 1 {
					t.Errorf("restart %d did not leave the task waiting: recover=%v opened=%d run=%+v questions=%d", restart, s.recover, b.opened, r, len(s.data.Questions))
				}
				b.mu.Unlock()
				s.mu.Unlock()
				if t.Failed() {
					return
				}
			}
			if !answered {
				if err := e.AnswerQuestion(t.Context(), ref, friday); err != nil {
					t.Fatal(err)
				}
			}
			if st := await(t, s, ref); st.Execution != "completed" {
				t.Fatal(st)
			}
			checkAnswerHandover(t, s)
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.opened != 1 {
				t.Fatalf("CLI was opened %d times", b.opened)
			}
		})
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
