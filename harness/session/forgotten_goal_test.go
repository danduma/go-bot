package sessionformat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForgottenIsCutFromTheGoal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "forgotten.json")
	store := openForgotten(t, path)
	c := newChatMarksChat(t)
	c.live.UseForgotten(store)
	goal := GoalSnapshot{ID: "g", Revision: 1, Objective: "Write the moving letter. The old address is Calle Luna 3.", Phase: "active", MaxGoalRounds: 3}
	change := func(operation string) {
		t.Helper()
		c.add("goal/change", GoalChange{Kind: "goal/change", Version: 1, Operation: operation, Goal: &goal, CreatedAt: 1, UpdatedAt: 1})
	}
	check := func(objective, reason string) {
		t.Helper()
		model, err := c.live.ModelGoal()
		if err != nil || model.Goal == nil || model.Goal.Objective != objective || model.Goal.Revision != goal.Revision {
			t.Fatalf("model sees goal %+v, %v; want %q", model.Goal, err, objective)
		}
		if blocked := model.Goal.BlockedReason; (blocked == nil) != (reason == "") || blocked != nil && blocked.Message != reason {
			t.Fatalf("model sees reason %+v, want %q", blocked, reason)
		}
		owner, err := c.live.Goal()
		if err != nil || owner.Goal.Objective != goal.Objective {
			t.Fatalf("the owner sees goal %+v, %v", owner.Goal, err)
		}
	}
	change("create")
	goal.Revision, goal.Phase = 2, "blocked"
	goal.BlockedReason = &GoalBlockReason{Code: "needs-input", Message: "Nobody opens at Calle Luna 3"}
	change("block")

	matches, err := store.Forget("chat", nil, forgottenPhrases(t, "Calle Luna 3"))
	if err != nil || len(matches) != 2 || matches[0].Kind != ForgottenGoal || matches[1].Kind != ForgottenGoal {
		t.Fatalf("forget = %+v, %v", matches, err)
	}
	if saved, err := os.ReadFile(path); err != nil || strings.Contains(string(saved), "Calle") {
		t.Fatalf("the file keeps the fact: %s, %v", saved, err)
	}
	check("Write the moving letter.", ForgottenText)
	if again, err := store.Find("chat", nil, forgottenPhrases(t, "Calle Luna 3")); err != nil || len(again) != 0 {
		t.Fatalf("found again: %+v, %v", again, err)
	}

	// A later change repeats the stored objective, also after a restart.
	goal.Revision, goal.Phase, goal.BlockedReason = 3, "active", nil
	change("resume")
	check("Write the moving letter.", "")
	c.restart()
	c.live.UseForgotten(openForgotten(t, path))
	check("Write the moving letter.", "")

	// What the owner says later is new, even if it is the same.
	goal.Revision = 4
	change("edit")
	check(goal.Objective, "")
}
