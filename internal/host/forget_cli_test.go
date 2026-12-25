package host

import (
	"context"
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
	h, err := openHostCLIAgents(t.Context(), t.TempDir(), clifixture.Unconfined{}, func(bool) []string { return nil }, settings, func(string, any) {}, cliagent.Options{})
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
