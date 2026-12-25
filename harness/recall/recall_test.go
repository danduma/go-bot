package recall

import (
	"context"
	"errors"
	"kami/harness/memory"
	"strings"
	"testing"
	"time"
)

func TestPoliciesAndSixTurnTags(t *testing.T) {
	f := memory.NewFolder(t.TempDir())
	if err := f.Prepare(); err != nil {
		t.Fatal(err)
	}
	for _, n := range []memory.Note{
		{Path: "topics/travel/topic.md", Type: "Topic", Title: "Travel", Body: "TRAVEL_TOPIC"},
		{Path: "topics/travel/preferences.md", Type: "Preference", Title: "Travel rules", Body: "TRAVEL_RULE"},
		{Path: "topics/company/topic.md", Type: "Topic", Title: "Company", Body: "COMPANY_TOPIC"},
		{Path: "topics/travel/lisbon.md", Type: "Note", Title: "Lisbon", Body: "LISBON_FACT"},
	} {
		if _, _, err := f.Save(t.Context(), n, memory.Source{By: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	e := Engine{Folder: f}
	turn := Turn{Topic: "company", Message: "@Travel plan"}
	got, err := e.Recall(t.Context(), "folder", turn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Always, "TRAVEL_RULE") || strings.Contains(got.Always, "LISBON_FACT") {
		t.Fatalf("wrong always notes: %+v", got)
	}
	turn.Message = "continue"
	turn.History = []string{"@Travel plan", "a", "b", "c", "d"}
	got, _ = e.Recall(t.Context(), "folder", turn)
	if !strings.Contains(got.Always, "TRAVEL_RULE") {
		t.Fatal("tag expired early")
	}
	turn.History = append(turn.History, "e")
	got, _ = e.Recall(t.Context(), "folder", turn)
	if strings.Contains(got.Always, "TRAVEL_RULE") {
		t.Fatal("old tag survived")
	}
	got, _ = e.Recall(t.Context(), "none", turn)
	if got.Always != "" || got.Chosen != "" {
		t.Fatal("none recalled notes")
	}
	turn.Message = "Lisbon"
	got, _ = e.Recall(t.Context(), "grep", turn)
	if !strings.Contains(got.Chosen, "LISBON_FACT") {
		t.Fatal("grep missed matching note")
	}
	got, _ = e.Recall(t.Context(), "walls", turn)
	if strings.Contains(got.Chosen, "LISBON_FACT") {
		t.Fatal("walls crossed topic")
	}
}

func TestScoutRetriesAndFallsBack(t *testing.T) {
	f := memory.NewFolder(t.TempDir())
	if err := f.Prepare(); err != nil {
		t.Fatal(err)
	}
	calls := 0
	e := Engine{Folder: f, Scout: func(context.Context, ScoutInput) (Selection, error) {
		calls++
		return Selection{}, errors.New("unavailable")
	}}
	got, err := e.Recall(t.Context(), "scout", Turn{Message: "hello"})
	if err != nil || calls != 2 || got.Failure == "" {
		t.Fatalf("fallback: %+v %v calls=%d", got, err, calls)
	}
}

func TestScoutDatesAddCommitmentsAndCalendarAndChooseGoals(t *testing.T) {
	f := memory.NewFolder(t.TempDir())
	if err := f.Prepare(); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.Save(t.Context(), memory.Note{Path: "commitments/trip.md", Type: "Commitment", Title: "Trip", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16", Body: "LISBON_OVERLAP"}, memory.Source{By: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC)
	e := Engine{Folder: f, Calendar: func(context.Context, time.Time, time.Time) ([]memory.Event, error) {
		return []memory.Event{{Item: "client", Title: "Client meeting", Starts: from, Ends: from.Add(time.Hour)}}, nil
	}, Scout: func(_ context.Context, input ScoutInput) (Selection, error) {
		if !strings.Contains(input.Index, "goal:launch") {
			t.Fatal("scout cannot choose goals")
		}
		return Selection{Notes: []Pick{{Path: "goal:launch", Mode: "mention"}}, Dates: []Dates{{From: from, To: from.AddDate(0, 0, 1)}}}, nil
	}}
	out, err := e.Recall(t.Context(), "scout", Turn{Message: "Schedule the meeting", Goals: []Goal{{Path: "goal:launch", Text: "Launch on time"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"LISBON_OVERLAP", "calendar:client", "Launch on time"} {
		if !strings.Contains(out.Chosen, want) {
			t.Fatalf("missing %s: %+v", want, out)
		}
	}
}

func TestFullOracleBackgroundAndStableAlways(t *testing.T) {
	f := memory.NewFolder(t.TempDir())
	if err := f.Prepare(); err != nil {
		t.Fatal(err)
	}
	for _, n := range []memory.Note{{Path: "people/anna.md", Title: "Anna", Type: "Person", Body: "ANNA_DETAIL"}, {Path: "people/ben.md", Title: "Ben", Type: "Person", Body: "BEN_DETAIL"}} {
		if _, _, err := f.Save(t.Context(), n, memory.Source{By: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	e := Engine{Folder: f, History: func(context.Context, Turn, int) (string, error) { return "PAST_CHAT", nil }}
	full, err := e.Recall(t.Context(), "full", Turn{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ANNA_DETAIL", "BEN_DETAIL", "PAST_CHAT"} {
		if !strings.Contains(full.Chosen, want) {
			t.Fatalf("full missed %s", want)
		}
	}
	oracle, err := e.Recall(t.Context(), "oracle", Turn{Oracle: []string{"people/anna.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(oracle.Chosen, "ANNA_DETAIL") || strings.Contains(oracle.Chosen, "BEN_DETAIL") {
		t.Fatal("oracle did not select exactly the supplied paths")
	}
	background, _ := e.Recall(t.Context(), "full", Turn{Background: true})
	if background.Chosen != "" {
		t.Fatal("background recalled extra notes")
	}
	a, _ := e.Recall(t.Context(), "folder", Turn{Message: "first"})
	b, _ := e.Recall(t.Context(), "folder", Turn{Message: "second"})
	if a.Always != b.Always {
		t.Fatal("unchanged notes changed stable prompt text")
	}
}

func TestRecallGoesOnWithWhatItCanRead(t *testing.T) {
	f := memory.NewFolder(t.TempDir())
	if err := f.Prepare(); err != nil {
		t.Fatal(err)
	}
	for _, n := range []memory.Note{
		{Path: memory.CorePath, Body: "CORE_FACT"},
		{Path: "commitments/trip.md", Type: "Commitment", Title: "Trip", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16", Body: "TRIP_FACT"},
	} {
		if _, _, err := f.Save(t.Context(), n, memory.Source{By: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	from := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC)
	e := Engine{Folder: f, Calendar: func(context.Context, time.Time, time.Time) ([]memory.Event, error) {
		return nil, errors.New("calendar is away")
	}, Scout: func(context.Context, ScoutInput) (Selection, error) {
		return Selection{Dates: []Dates{{From: from, To: from.AddDate(0, 0, 1)}}}, nil
	}}
	got, err := e.Recall(t.Context(), "scout", Turn{Message: "Trip"})
	if err != nil || !strings.Contains(got.Chosen, "TRIP_FACT") || !strings.Contains(got.Failure, "calendar is away") {
		t.Fatalf("without the calendar: %+v %v", got, err)
	}
	t.Setenv("PATH", "")
	got, err = e.Recall(t.Context(), "grep", Turn{Message: "Trip"})
	if err != nil || !strings.Contains(got.Always, "CORE_FACT") || got.Failure == "" {
		t.Fatalf("without ripgrep: %+v %v", got, err)
	}
}

func TestGoalsMatchLikeNotes(t *testing.T) {
	f := memory.NewFolder(t.TempDir())
	if err := f.Prepare(); err != nil {
		t.Fatal(err)
	}
	got, err := Engine{Folder: f}.Recall(t.Context(), "grep", Turn{Message: "Lisbon?", Goals: []Goal{{Path: "goal:1", Text: "Move to Lisbon"}, {Path: "goal:2", Text: "Run a marathon"}}})
	if err != nil || !strings.Contains(got.Chosen, "Move to Lisbon") || strings.Contains(got.Chosen, "marathon") {
		t.Fatalf("goals: %+v %v", got, err)
	}
}

func TestGoalRecallRecordsModeAndAlwaysReason(t *testing.T) {
	folder := memory.NewFolder(t.TempDir())
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	engine := Engine{Folder: folder, Scout: func(context.Context, ScoutInput) (Selection, error) {
		return Selection{Notes: []Pick{{Path: "goal:other", Mode: "mention"}}}, nil
	}}
	result, err := engine.Recall(t.Context(), "scout", Turn{Topic: "work", Goals: []Goal{
		{Path: "goal:current", Topic: "work", Text: "CURRENT_GOAL"},
		{Path: "goal:other", Topic: "travel", Text: "OTHER_GOAL"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.AlwaysGoals, "CURRENT_GOAL") || !strings.Contains(result.Always, "CURRENT_GOAL") || strings.Contains(result.AlwaysNotes, "CURRENT_GOAL") || strings.Contains(result.AlwaysUser, "CURRENT_GOAL") {
		t.Fatalf("current goal did not keep its own runtime section: %+v", result)
	}
	found := map[string]Pick{}
	for _, pick := range result.Notes {
		found[pick.Path] = pick
	}
	if pick := found["goal:current"]; pick.Mode != "silent" || pick.Why != "always" {
		t.Fatalf("current goal missing from recall record: %+v", result.Notes)
	}
	if pick := found["goal:other"]; pick.Mode != "mention" || !strings.Contains(result.Chosen, "(mention)") {
		t.Fatalf("chosen goal lost its mention instruction: %+v %s", result.Notes, result.Chosen)
	}
}

func TestWallsRecallsGoalsOfTaggedTopics(t *testing.T) {
	folder := memory.NewFolder(t.TempDir())
	if _, _, err := folder.Save(t.Context(), memory.Note{Path: "topics/travel/topic.md", Type: "Topic", Title: "Travel"}, memory.Source{By: "test"}); err != nil {
		t.Fatal(err)
	}
	result, err := (Engine{Folder: folder}).Recall(t.Context(), "walls", Turn{Topic: "work", Message: "@Travel plan", Goals: []Goal{
		{Path: "goal:trip", Topic: "travel", Text: "TAGGED_GOAL"},
		{Path: "goal:family", Topic: "personal", Text: "UNRELATED_GOAL"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Chosen, "TAGGED_GOAL") || strings.Contains(result.Chosen, "UNRELATED_GOAL") {
		t.Fatalf("goals did not follow the walls policy: %+v", result)
	}
}
