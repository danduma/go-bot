package host

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kami/enginebridge"
	"kami/harness/memory"
	"kami/internal/engineadapters/cliagent"
	"kami/internal/testsupport/clifixture"
)

// The Host gives the engine only the match, so this goes through the same interface as
// an approved request.
func TestForgettingReachesTheRealCLIEngine(t *testing.T) {
	settings, _ := hostTestAccount(t)
	h, err := openHostCLIAgents(t.Context(), t.TempDir(), clifixture.Unconfined{}, func(bool) []string { return nil }, settings, func(string, any) {}, cliagent.Options{}, taskHooks{})
	if err != nil || h == nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	create := func(text string) string {
		s, err := h.Engine.Create(t.Context(), enginebridge.SessionOptions{Workspace: t.TempDir(), Scope: "fixture", Context: enginebridge.SessionContext{Text: text}})
		if err != nil {
			t.Fatal(err)
		}
		return s.Ref().Handle
	}
	task, other := create("Work for the owner. They lived at Zebra Street 9."), create("Work for the owner.")
	phrases, err := memory.NewPhrases([]string{"zebra street"})
	if err != nil {
		t.Fatal(err)
	}
	var tasks cliForgetter = &cliCopies{engine: h.Engine}
	found, err := tasks.MatchSessions(t.Context(), phrases.In)
	if err != nil || !slices.Equal(found, []string{task}) {
		t.Fatal(found, err)
	}
	removed, pending, err := tasks.ForgetSessions(t.Context(), found)
	if err != nil || len(pending) != 0 || !slices.Equal(removed, found) {
		t.Fatal(removed, pending, err)
	}
	journal := func(id string) string {
		data, err := os.ReadFile(filepath.Join(h.Engine.Root, id, "journal.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if text := journal(task); strings.Contains(text, "Zebra") || !strings.Contains(text, "Work for the owner.") {
		t.Fatal(text)
	}
	if !strings.Contains(journal(other), "Work for the owner.") {
		t.Fatal("another task was changed")
	}
}

// The worker printed a file with its own tool. The fact is far behind what Kami shows of
// that, in other capitals and over two lines, and once more where the shown text ends.
func TestForgettingFindsWhatAWorkersOwnToolsPrinted(t *testing.T) {
	open, err := os.ReadFile(filepath.Join("..", "engineadapters", "cliagent", "testdata", "open.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	command := "cat notes.md. " + strings.Repeat("x", 478) + ". Zebra Street 9."
	item := fmt.Sprintf(`"id":"tool","type":"commandExecution","command":%q`, command)
	output := fmt.Sprintf("%q", strings.Repeat("An ordinary line.\n", 400)+"They lived at ZEBRA\nStreet 9.\n")
	path := filepath.Join(t.TempDir(), "codex.jsonl")
	if err := os.WriteFile(path, append(open, []byte(`{"in":{"id":3,"jsonrpc":"2.0","method":"turn/start","params":{"clientUserMessageId":"$first","...":true}}}
{"out":{"id":3,"result":{"turn":{"id":"turn"}}}}
{"out":{"method":"turn/started","params":{"threadId":"fixture","turn":{"id":"turn"}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn","item":{"type":"userMessage","id":"user-one","clientId":"$first"}}}}
{"out":{"method":"item/started","params":{"threadId":"fixture","turnId":"turn","item":{`+item+`}}}}
{"out":{"method":"item/completed","params":{"threadId":"fixture","turnId":"turn","item":{`+item+`,"aggregatedOutput":`+output+`}}}}
{"out":{"method":"turn/completed","params":{"threadId":"fixture","turn":{"id":"turn","status":"completed"}}}}
`)...), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := cliagent.Open(t.Context(), cliagent.Options{Root: t.TempDir(), Backend: recordedCodex{t, path}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	s, err := e.Create(t.Context(), enginebridge.SessionOptions{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Submit(t.Context(), taskInput())
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the turn ends", func() bool {
		state, err := s.Inspect(t.Context(), r)
		return err == nil && state.Terminal()
	})
	phrases, err := memory.NewPhrases([]string{"zebra street"})
	if err != nil {
		t.Fatal(err)
	}
	tasks := &cliCopies{engine: e}
	found, err := tasks.MatchSessions(t.Context(), phrases.In)
	if err != nil || !slices.Equal(found, []string{s.Ref().Handle}) {
		t.Fatal(found, err)
	}
	if removed, _, err := tasks.ForgetSessions(t.Context(), found); err != nil || !slices.Equal(removed, found) {
		t.Fatal(removed, err)
	}
	journal, err := os.ReadFile(filepath.Join(e.Root, s.Ref().Handle, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if text := string(journal); strings.Contains(strings.ToLower(text), "zebra") || !strings.Contains(text, "Tool: shell cat notes.md.") {
		t.Fatal(text)
	}
}
