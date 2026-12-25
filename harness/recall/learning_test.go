package recall

import (
	"errors"
	"strings"
	"testing"
	"time"

	"kami/harness/memory"
)

func TestLearningPreferenceEditReachesNextRecall(t *testing.T) {
	ctx := t.Context()
	folder := memory.NewFolder(t.TempDir())
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	source := memory.Source{By: "owner", Resource: "kami-session:synthetic-travel#12"}
	note := memory.Note{Path: "me/preferences.md", Type: "Preference", Title: "Preferences everywhere", Body: "inferred: QUIET_FARES\nWhy: Three dismissed fare updates.\nHow to apply: Do not send fare updates.\nSource: synthetic-travel#12, #20, #30\nDate: 2026-12-25"}
	if _, _, err := folder.Save(ctx, note, source); err != nil {
		t.Fatal(err)
	}
	engine := Engine{Folder: folder}
	tomorrow := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)
	got, err := engine.Recall(ctx, "folder", Turn{Topic: "work", Message: "Plan tomorrow", Now: tomorrow})
	if err != nil || !strings.Contains(got.Always, "QUIET_FARES") || !strings.Contains(got.Always, LearningRules) {
		t.Fatalf("cross-topic next day: %+v %v", got, err)
	}
	stale, err := folder.Read(note.Path)
	if err != nil {
		t.Fatal(err)
	}
	edited := stale
	edited.Body = "RESUME_FARES\nWhy: The owner asked to resume.\nHow to apply: Send relevant fare updates.\nSource: synthetic-work#40\nDate: 2026-12-26"
	if _, _, err := folder.Save(ctx, edited, memory.Source{By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := folder.Save(ctx, stale, source); !errors.Is(err, memory.ErrChanged) {
		t.Fatalf("stale learning overwrote edit: %v", err)
	}
	got, err = engine.Recall(ctx, "folder", Turn{Topic: "travel", Message: "Any news?", Now: tomorrow.Add(time.Hour)})
	if err != nil || !strings.Contains(got.Always, "RESUME_FARES") || strings.Contains(got.Always, "QUIET_FARES") {
		t.Fatalf("edit not applied to next request: %+v %v", got, err)
	}
}

func TestLearningTopicRuleStaysScoped(t *testing.T) {
	folder := memory.NewFolder(t.TempDir())
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := folder.Save(t.Context(), memory.Note{Path: "topics/travel/preferences.md", Type: "Preference", Title: "Travel preferences", Body: "TRAVEL_ONLY_RULE\nWhy: Not relevant here.\nHow to apply: Keep work details out of travel plans."}, memory.Source{By: "owner"}); err != nil {
		t.Fatal(err)
	}
	engine := Engine{Folder: folder}
	for _, topic := range []string{"travel", "work"} {
		got, err := engine.Recall(t.Context(), "folder", Turn{Topic: topic, Background: true})
		if err != nil || strings.Contains(got.Always, "TRAVEL_ONLY_RULE") != (topic == "travel") {
			t.Fatalf("%s: %+v %v", topic, got, err)
		}
	}
}
