package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/memory"
	"kami/harness/recall"
	"kami/internal/board"
)

func TestRecallPlaceKnowsTheTopicAndTheOpenGoals(t *testing.T) {
	folder := memory.NewFolder(t.TempDir())
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder.Root(), "topics", "travel", "topic.md")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("---\ntype: Topic\ntitle: Travel\nx-session: travel-chat\n---\n\nx-session: other-chat\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pages, err := board.Open(filepath.Join(t.TempDir(), "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Launch on time", "Learn to swim"} {
		goal, err := pages.CreateGoal(board.GoalChange{Title: &title})
		if err != nil {
			t.Fatal(err)
		}
		if done := true; title == "Learn to swim" {
			if _, err = pages.UpdateGoal(goal.ID, board.GoalChange{Done: &done}); err != nil {
				t.Fatal(err)
			}
		}
	}
	got := recallPlace(folder, "travel-chat", false, pages, recall.Turn{})
	if got.Topic != "travel" || got.Main || got.Audience != "owner" || len(got.Goals) != 1 || !strings.Contains(got.Goals[0].Text, "Launch on time") {
		t.Fatalf("topic chat: %+v", got)
	}
	if got = recallPlace(folder, "other-chat", true, pages, recall.Turn{}); got.Topic != "" || !got.Main {
		t.Fatalf("a mention in the text made a topic: %+v", got)
	}
}
