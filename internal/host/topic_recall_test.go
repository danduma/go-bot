package host

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"kami/harness/memory"
	"kami/harness/recall"
	sessionformat "kami/harness/session"
	"kami/harness/tools"
	"kami/internal/board"
)

func TestTopicRecallMemberMovesAndCurrentTopics(t *testing.T) {
	root, service := topicFixture(t)
	folder := memory.NewFolder(filepath.Join(root, "memory"))
	travel, err := service.Get("travel")
	if err != nil {
		t.Fatal(err)
	}
	work, err := service.Get("work")
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range []memory.Note{
		{Path: "topics/travel/preferences.md", Type: "Preference", Body: "TRAVEL_RULE"},
		{Path: "topics/work/preferences.md", Type: "Preference", Body: "WORK_RULE"},
	} {
		if _, _, err := folder.Save(t.Context(), note, memory.Source{By: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	child := uuid.NewString()
	if err := (topicChats{root: root, claim: (&sessionformat.ProcessClaims{}).Acquire}).EnsureTopicChat(t.Context(), child, "Side", ""); err != nil {
		t.Fatal(err)
	}
	check := func(id string, main bool, want, has, absent string) {
		t.Helper()
		turn := recallPlace(folder, id, main, nil, recall.Turn{}, service)
		if turn.Topic != want || turn.Main != main {
			t.Fatalf("place: %+v", turn)
		}
		got, err := (recall.Engine{Folder: folder}).Recall(t.Context(), "folder", turn)
		if err != nil {
			t.Fatal(err)
		}
		if has != "" && !strings.Contains(got.Always, has) || absent != "" && strings.Contains(got.Always, absent) {
			t.Fatalf("context: %s", got.Always)
		}
	}
	check(child, false, "", "", "TRAVEL_RULE")
	if err := service.MoveChat(t.Context(), child, travel.Slug); err != nil {
		t.Fatal(err)
	}
	check(child, false, travel.Slug, "TRAVEL_RULE", "WORK_RULE")
	check(travel.SessionID, false, travel.Slug, "TRAVEL_RULE", "WORK_RULE")
	if err := service.MoveChat(t.Context(), child, work.Slug); err != nil {
		t.Fatal(err)
	}
	check(child, false, work.Slug, "WORK_RULE", "TRAVEL_RULE")
	if err := service.MoveChat(t.Context(), child, ""); err != nil {
		t.Fatal(err)
	}
	check(child, false, "", "", "TRAVEL_RULE")
	check("main", true, "", "", "WORK_RULE")
}

func TestTopicRecallMultiwordTagsAndSavedSlugAfterRename(t *testing.T) {
	root, service := topicFixture(t)
	folder := memory.NewFolder(filepath.Join(root, "memory"))
	topic, err := service.Create(t.Context(), "Client Work")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := folder.Save(t.Context(), memory.Note{Path: "topics/" + topic.Slug + "/preferences.md", Type: "Preference", Body: "CLIENT_RULE"}, memory.Source{By: "owner"}); err != nil {
		t.Fatal(err)
	}
	check := func(turn recall.Turn, want bool) recall.Turn {
		t.Helper()
		turn = recallPlace(folder, "main", true, nil, turn, service)
		got, err := (recall.Engine{Folder: folder}).Recall(t.Context(), "folder", turn)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got.Always, "CLIENT_RULE") != want {
			t.Fatalf("tags %+v: %s", turn, got.Always)
		}
		return turn
	}
	saved := check(recall.Turn{Message: "Discuss @Client Work."}, true)
	check(recall.Turn{Message: "Continue", History: []string{"Discuss @Client Work.", "a", "b", "c", "d"}}, true)
	if _, err := service.Rename(t.Context(), topic.Slug, "Launch planning"); err != nil {
		t.Fatal(err)
	}
	check(saved, true)
	check(recall.Turn{Message: "Discuss @Launch planning."}, true)
	check(recall.Turn{Message: "Continue", History: []string{saved.Message, "a", "b", "c", "d", "e"}, HistoryTopics: [][]string{saved.MessageTopics, nil, nil, nil, nil, nil}}, false)
	if _, err := service.Archive(t.Context(), topic.Slug, true); err != nil {
		t.Fatal(err)
	}
	check(recall.Turn{Message: "Discuss @Launch planning."}, false)
}

func TestTopicMessageKeepsItsTopicWhenAnotherTakesTheName(t *testing.T) {
	root, service := topicFixture(t)
	folder := memory.NewFolder(filepath.Join(root, "memory"))
	accept := func(text string) []string {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"role": "user", "source": map[string]string{"kind": "user"}, "content": []map[string]string{{"type": "text", "text": text}}})
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := prepareTopicMessage(service)(t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		var message struct{ Source struct{ Topics []string } }
		if err := json.Unmarshal(prepared, &message); err != nil {
			t.Fatal(err)
		}
		return message.Source.Topics
	}
	before := accept("Ask @Work")
	if _, err := service.Rename(t.Context(), "work", "Clients"); err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(t.Context(), "Work")
	if err != nil {
		t.Fatal(err)
	}
	after := accept("Ask @Work")
	if !reflect.DeepEqual(before, []string{"work"}) || !reflect.DeepEqual(after, []string{created.Slug}) {
		t.Fatalf("saved topics: %q, then %q", before, after)
	}
	turn := recallPlace(folder, "main", true, nil, recall.Turn{Message: "Continue", History: []string{"Ask @Work", "Ask @Work"}, HistoryTopics: [][]string{before, after}}, service)
	if !reflect.DeepEqual(turn.HistoryTopics, [][]string{before, after}) {
		t.Fatalf("history topics: %q", turn.HistoryTopics)
	}
}

func TestTopicRecallMainChatFilesBySubject(t *testing.T) {
	root, service := topicFixture(t)
	folder := memory.NewFolder(filepath.Join(root, "memory"))
	tool := tools.NativeMemory{Folder: folder, Source: func(context.Context) memory.Source {
		return memory.Source{By: "kami/test", Resource: "kami-session:main", Title: "Main chat"}
	}}
	// This is the real memory tool called from the main chat, with an explicit
	// subject folder rather than the conversation's source title.
	if _, err := tool.Execute(t.Context(), []byte(`{"action":"save","place":"topics/travel","title":"Rail pass","body":"Use trains for the next holiday."}`)); err != nil {
		t.Fatal(err)
	}
	notes, err := folder.Notes()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, note := range notes {
		if note.Title == "Rail pass" {
			found = true
			if !strings.HasPrefix(note.Path, "topics/travel/") || !strings.Contains(string(note.Bytes()), "kami-session:main") {
				t.Fatalf("wrong filing or source: %s", note.Bytes())
			}
		}
	}
	if !found {
		t.Fatal("main-chat fact missing")
	}
	turn := recallPlace(folder, "main", true, nil, recall.Turn{}, service)
	if turn.Topic != "" {
		t.Fatal("main chat acquired a current topic")
	}
}

func TestAGoalComesUpInItsTopic(t *testing.T) {
	root, service := topicFixture(t)
	folder := memory.NewFolder(filepath.Join(root, "memory"))
	pages, err := board.Open(filepath.Join(root, "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	pages.CheckTopic = func(slug string) error { _, err := service.Active(slug); return err }
	title, slug := "Learn to sail", "travel"
	if _, err := pages.CreateGoal(board.GoalChange{Title: &title, Topic: &slug}); err != nil {
		t.Fatal(err)
	}
	for _, place := range []string{"travel", "work"} {
		topic, err := service.Get(place)
		if err != nil {
			t.Fatal(err)
		}
		got, err := (recall.Engine{Folder: folder}).Recall(t.Context(), "folder", recallPlace(folder, topic.SessionID, false, pages, recall.Turn{Message: "Hello"}, service))
		if err != nil || strings.Contains(got.Always, title) != (place == slug) {
			t.Fatalf("%s: %q %v", place, got.Always, err)
		}
	}
	if _, err := service.Archive(t.Context(), slug, true); err != nil {
		t.Fatal(err)
	}
	other := "Sail again"
	if _, err := pages.CreateGoal(board.GoalChange{Title: &other, Topic: &slug}); err == nil {
		t.Fatal("a goal was put in an archived topic")
	}
}
