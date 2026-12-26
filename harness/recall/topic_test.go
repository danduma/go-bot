package recall

import (
	"strings"
	"testing"

	"kami/harness/memory"
)

func TestArchivedTopicsStayReadableWithoutBecomingActiveTags(t *testing.T) {
	folder := memory.NewFolder(t.TempDir())
	for _, note := range []memory.Note{
		{Path: "topics/travel/topic.md", Type: "Topic", Title: "Journeys", State: "archived", Description: "OLD_TOPIC_SUMMARY", Body: "OLD_TOPIC_BODY"},
		{Path: "topics/travel/preferences.md", Type: "Preference", Body: "OLD_TOPIC_RULE"},
		{Path: "topics/work/topic.md", Type: "Topic", Title: "Work", Description: "ACTIVE_TOPIC_SUMMARY"},
	} {
		if _, _, err := folder.Save(t.Context(), note, memory.Source{By: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	engine := Engine{Folder: folder}
	for _, text := range []string{"Continue", "@Journeys", "@travel"} {
		got, err := engine.Recall(t.Context(), "folder", Turn{Main: true, Message: text})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got.Always, "OLD_TOPIC_") || !strings.Contains(got.Always, "ACTIVE_TOPIC_SUMMARY") {
			t.Fatalf("archived context: %s", got.Always)
		}
	}
	got, err := engine.Recall(t.Context(), "oracle", Turn{Oracle: []string{"topics/travel/topic.md"}})
	if err != nil || !strings.Contains(got.Chosen, "OLD_TOPIC_BODY") {
		t.Fatalf("archive became a read barrier: %+v %v", got, err)
	}
}

func TestSavedTopicBindingsUseTheSixMessageWindow(t *testing.T) {
	folder := memory.NewFolder(t.TempDir())
	for _, note := range []memory.Note{
		{Path: "topics/work/topic.md", Type: "Topic", Title: "Work"},
		{Path: "topics/work/preferences.md", Type: "Preference", Body: "WORK_RULE"},
	} {
		if _, _, err := folder.Save(t.Context(), note, memory.Source{By: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	engine := Engine{Folder: folder}
	turn := Turn{Message: "Continue", MessageTopics: []string{}, History: []string{"old tag", "a", "b", "c", "d"}, HistoryTopics: [][]string{{"work"}, {}, {}, {}, {}}}
	result, err := engine.Recall(t.Context(), "folder", turn)
	if err != nil || !strings.Contains(result.Always, "WORK_RULE") {
		t.Fatalf("tag expired early: %+v %v", result, err)
	}
	turn.History = append(turn.History, "e")
	turn.HistoryTopics = append(turn.HistoryTopics, []string{})
	result, err = engine.Recall(t.Context(), "folder", turn)
	if err != nil || strings.Contains(result.Always, "WORK_RULE") {
		t.Fatalf("tag survived its window: %+v %v", result, err)
	}
	turn = Turn{Message: "Previously unresolved @Work", MessageTopics: []string{}}
	result, err = engine.Recall(t.Context(), "folder", turn)
	if err != nil || strings.Contains(result.Always, "WORK_RULE") {
		t.Fatalf("saved empty tags rebound: %+v %v", result, err)
	}
}

func TestTheAgentForAllTopicsHasTheirRules(t *testing.T) {
	folder := memory.NewFolder(t.TempDir())
	for _, note := range []memory.Note{
		{Path: "topics/travel/topic.md", Type: "Topic", Title: "Travel", Description: "Trips", Body: "TRAVEL_BODY"},
		{Path: "topics/travel/preferences.md", Type: "Preference", Body: "TRAVEL_RULE"},
		{Path: "topics/old/topic.md", Type: "Topic", Title: "Old", State: "archived"},
		{Path: "topics/old/preferences.md", Type: "Preference", Body: "OLD_RULE"},
	} {
		if _, _, err := folder.Save(t.Context(), note, memory.Source{By: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, all := range []bool{true, false} {
		got, err := (Engine{Folder: folder}).Recall(t.Context(), "folder", Turn{Background: true, AllRules: all})
		if err != nil || strings.Contains(got.AlwaysNotes, "TRAVEL_RULE") != all || strings.Contains(got.Always, "TRAVEL_BODY") || strings.Contains(got.Always, "OLD_RULE") {
			t.Fatalf("%v: %+v %v", all, got, err)
		}
	}
}
