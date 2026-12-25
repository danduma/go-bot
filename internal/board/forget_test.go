package board

import (
	"errors"
	"os"
	"strings"
	"testing"

	"kami/harness/memory"
)

func TestForgetTakesOnlyWhatWasApproved(t *testing.T) {
	store, path := open(t)
	title, detail := "Learn Portuguese", "Reach B1. The class is at Rua Augusta 7."
	goal, err := store.CreateGoal(GoalChange{Title: &title, Detail: &detail})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddPost(Post{Title: "Harbour", Body: "The bridge is open.", Sources: []Source{{Title: "Map", URL: "https://example.com/rua-augusta-7"}, {Title: "City", URL: "https://example.com/city"}}}); err != nil {
		t.Fatal(err)
	}
	phrases, err := memory.NewPhrases([]string{"Rua Augusta 7"})
	if err != nil {
		t.Fatal(err)
	}
	cuts := store.PreviewForget(phrases)
	if len(cuts) != 2 || cuts[0].Whole || cuts[0].Path != "goal:"+goal.ID || len(cuts[0].Texts) != 1 || cuts[1].Texts[0] != "Map https://example.com/rua-augusta-7" {
		t.Fatalf("%+v", cuts)
	}
	if state := store.Snapshot(); state.Goals[0].Detail != detail || len(state.Feed[0].Sources) != 2 {
		t.Fatalf("the preview changed the pages: %+v", state)
	}

	progress := "Asked at Rua Augusta 7."
	if _, err := store.UpdateGoal(goal.ID, GoalChange{Progress: &progress}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ForgetApproved(phrases, cuts); !errors.Is(err, memory.ErrChanged) {
		t.Fatal("removed text that the owner did not see", err)
	}
	if state := store.Snapshot(); state.Goals[0].Detail != detail || len(state.Feed[0].Sources) != 2 {
		t.Fatalf("something was removed: %+v", state)
	}

	if gone, err := store.ForgetApproved(phrases, store.PreviewForget(phrases)); err != nil || len(gone) != 2 {
		t.Fatal(gone, err)
	}
	state := store.Snapshot()
	if state.Goals[0].Detail != "Reach B1." || state.Goals[0].Progress != "" || state.Feed[0].Body != "The bridge is open." || len(state.Feed[0].Sources) != 1 || state.Feed[0].Sources[0].Title != "City" {
		t.Fatalf("%+v", state)
	}
	if data, err := os.ReadFile(path); err != nil || strings.Contains(strings.ToLower(string(data)), "augusta") {
		t.Fatal(string(data), err)
	}
	if gone, err := store.ForgetApproved(phrases, nil); err != nil || gone != nil {
		t.Fatal("nothing is left, which is fine", gone, err)
	}
}
