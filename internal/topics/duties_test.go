package topics

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/harness/schedule"
)

const mondays = "DTSTART;TZID=Europe/London:20270104T090000\nRRULE:FREQ=WEEKLY;BYDAY=MO"

// dutyFixture has the real notes and the real schedule file. Restart opens both again.
type dutyFixture struct {
	*Duties
	t         *testing.T
	service   *Service
	schedules *schedule.Service
	root      string
	published []string
	stop      context.CancelFunc
}

func newDutyFixture(t *testing.T) *dutyFixture {
	t.Helper()
	service, _ := fixture(t)
	if err := service.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := &dutyFixture{t: t, service: service, root: t.TempDir()}
	f.open()
	t.Cleanup(func() { f.stop() })
	return f
}

func (f *dutyFixture) open() {
	f.t.Helper()
	var err error
	f.schedules, err = schedule.NewHostService(schedule.FileStore{Path: filepath.Join(f.root, "schedule.json")},
		func(context.Context, string) error { return nil },
		func(context.Context, string, string) (string, error) {
			return "", errors.New("nothing is due in this test")
		})
	if err != nil {
		f.t.Fatal(err)
	}
	var published []string
	if f.Duties, err = NewDuties(f.service, f.schedules, filepath.Join(f.root, "duties.json"), func(topic Topic) { published = append(published, topic.Slug) }); err != nil {
		f.t.Fatal(err)
	}
	if err := f.schedules.Start(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	f.stop = f.schedules.Close
	if err := f.Sync(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	f.published = published
}

func (f *dutyFixture) restart() {
	f.t.Helper()
	f.stop()
	f.open()
}

func (f *dutyFixture) entry(duty Duty) schedule.Entry {
	f.t.Helper()
	entry, err := f.schedules.ViewTask(duty.ScheduleID)
	if err != nil {
		f.t.Fatal(err)
	}
	return entry
}

func (f *dutyFixture) file(duty Duty) string {
	return filepath.Join(f.service.folder.Root(), filepath.FromSlash(duty.Path))
}

// rewrite changes the note as an editor does.
func (f *dutyFixture) rewrite(duty Duty, old, now string) {
	f.t.Helper()
	data, err := os.ReadFile(f.file(duty))
	if err != nil || !strings.Contains(string(data), old) {
		f.t.Fatalf("%q is not in %s (%v)", old, data, err)
	}
	if err := os.WriteFile(f.file(duty), []byte(strings.Replace(string(data), old, now, 1)), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *dutyFixture) posts() Duty {
	f.t.Helper()
	duty, err := f.Set(f.t.Context(), "work", DutyChange{Title: "Draft posts", When: OnSchedule, Schedule: mondays, Instructions: "Draft three posts.\n\nAsk before publishing."})
	if err != nil || duty.Problem != "" {
		f.t.Fatalf("%+v %v", duty, err)
	}
	return duty
}

func TestDraftThreePostsEveryMonday(t *testing.T) {
	f := newDutyFixture(t)
	duty := f.posts()
	topic, _ := f.service.Get("work")
	entry := f.entry(duty)
	if duty.Path != "topics/work/duties/draft-posts.md" || duty.Paused || duty.NextRun == "" || entry.Status != "active" || entry.SessionID != topic.SessionID ||
		entry.Topic != "work" || entry.Duty != duty.Path || entry.Record.Prompt != "Draft three posts.\n\nAsk before publishing." {
		t.Fatalf("%+v %+v", duty, entry)
	}
	note, err := f.service.folder.Read(duty.Path)
	if err != nil || note.Type != "Duty" || note.State != "active" || note.Key("x-when") != "schedule" || note.Key("x-schedule") != entry.Record.RRule {
		t.Fatalf("%s %v", note.Bytes(), err)
	}
	// Saying it again changes that duty and makes no second one.
	again, err := f.Set(t.Context(), "work", DutyChange{Title: "Draft posts", Instructions: "Draft four posts."})
	if err != nil || again.Path != duty.Path || f.entry(again).Record.Prompt != "Draft four posts." || again.Schedule != duty.Schedule {
		t.Fatalf("%+v %v", again, err)
	}
	if rows, _ := f.List("work"); len(rows) != 1 {
		t.Fatal(rows)
	}
	if _, err := f.Set(t.Context(), "work", DutyChange{Duty: "draft-posts", Schedule: "every Monday"}); !errors.Is(err, schedule.ErrInvalid) {
		t.Fatal("times that cannot be read were saved", err)
	}
}

func TestPausingADutyHoldsAcrossARestart(t *testing.T) {
	for name, pause := range map[string]func(*dutyFixture, Duty) error{
		"told": func(f *dutyFixture, d Duty) error { _, err := f.Pause(f.t.Context(), "work", d.Slug, true); return err },
		"note": func(f *dutyFixture, d Duty) error {
			f.rewrite(d, "x-state: active", "x-state: paused")
			return f.Sync(f.t.Context())
		},
		"tasks": func(f *dutyFixture, d Duty) error {
			off := false
			_, err := f.schedules.EditTask(f.t.Context(), "", schedule.EditRequest{ID: d.ScheduleID, Action: "update", Patch: &schedule.Patch{Active: &off}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDutyFixture(t)
			duty := f.posts()
			if err := pause(f, duty); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				rows, err := f.List("work")
				if err != nil || len(rows) != 1 || !rows[0].Paused || rows[0].NextRun != "" || f.entry(duty).Status != "paused" {
					t.Fatalf("%+v %v", rows, err)
				}
				f.restart()
			}
			if duty, err := f.Pause(t.Context(), "work", "Draft posts", false); err != nil || duty.Paused || f.entry(duty).Status != "active" {
				t.Fatalf("%+v %v", duty, err)
			}
		})
	}
}

func TestEditsWhileTheHostWasOff(t *testing.T) {
	f := newDutyFixture(t)
	duty := f.posts()
	f.stop()
	f.rewrite(duty, "BYDAY=MO", "BYDAY=FR")
	f.open()
	if entry := f.entry(duty); !strings.Contains(entry.Record.RRule, "BYDAY=FR") {
		t.Fatal(entry.Record.RRule)
	}
	f.stop()
	if err := os.Remove(f.file(duty)); err != nil {
		t.Fatal(err)
	}
	f.open()
	if _, err := f.schedules.ViewTask(duty.ScheduleID); !errors.Is(err, schedule.ErrNotFound) {
		t.Fatal("the schedule outlived its note", err)
	}
}

func TestAnEditIsNoticedWhenTheFolderIsRead(t *testing.T) {
	f := newDutyFixture(t)
	duty := f.posts()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	defer func() { cancel(); <-done }()
	f.rewrite(duty, "x-state: active", "x-state: paused")
	deadline := time.Now().Add(5 * time.Second)
	for f.entry(duty).Status != "paused" {
		if time.Now().After(deadline) {
			t.Fatal("not noticed")
		}
		if _, err := f.service.folder.Notes(); err != nil { // As recall does for every message.
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestADutyThatCannotBeFollowedRestsAndSaysWhy(t *testing.T) {
	f := newDutyFixture(t)
	duty := f.posts()
	other, err := f.Set(t.Context(), "travel", DutyChange{Title: "Fares", When: OnSchedule, Schedule: mondays, Instructions: "Check fares."})
	if err != nil {
		t.Fatal(err)
	}
	for _, edit := range [][2]string{{"x-when: schedule", "x-when: [schedule"}, {"FREQ=WEEKLY", "FREQ=SOMETIMES"}} {
		f.rewrite(duty, edit[0], edit[1])
		if err := f.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		rows, err := f.List("work")
		if err != nil || len(rows) != 1 || rows[0].Problem == "" || f.entry(duty).Status != "paused" || f.entry(other).Status != "active" {
			t.Fatalf("%s: %+v %v", edit[1], rows, err)
		}
		f.rewrite(duty, edit[1], edit[0])
		if err := f.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		if rows, _ := f.List("work"); rows[0].Problem != "" || f.entry(duty).Status != "active" {
			t.Fatalf("after it was put right: %+v", rows)
		}
	}
}

func TestAnArchivedTopicsDutiesRest(t *testing.T) {
	f := newDutyFixture(t)
	duty := f.posts()
	for _, archived := range []bool{true, false} {
		if _, err := f.service.Archive(t.Context(), "work", archived); err != nil {
			t.Fatal(err)
		}
		if err := f.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
		if active := f.entry(duty).Status == "active"; active == archived {
			t.Fatalf("archived %v, active %v", archived, active)
		}
	}
}

func TestTheTasksPageChangesTheNote(t *testing.T) {
	f := newDutyFixture(t)
	duty := f.posts()
	title, prompt := "Weekly posts", "Draft two posts."
	entry, err := f.schedules.EditTask(t.Context(), "", schedule.EditRequest{ID: duty.ScheduleID, Action: "update", Patch: &schedule.Patch{Title: &title, Prompt: &prompt,
		Timing: &schedule.Timing{Kind: "weekly", Weekly: &schedule.LocalTimeInput{Time: "08:15:00", TimeZone: "Europe/London", Weekdays: []int{2}}}}})
	if err != nil || entry.Record.Title != title || entry.Record.Prompt != prompt {
		t.Fatalf("%+v %v", entry, err)
	}
	note, err := f.service.folder.Read(duty.Path)
	if err != nil || note.Title != title || note.Text() != prompt || !strings.Contains(note.Key("x-schedule"), "T081500\nRRULE:FREQ=WEEKLY;BYDAY=TU") {
		t.Fatalf("%s %v", note.Bytes(), err)
	}
	if _, err := f.schedules.EditTask(t.Context(), "", schedule.EditRequest{ID: duty.ScheduleID, Action: "delete"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.file(duty)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the note is still there", err)
	}
	if _, err := f.schedules.ViewTask(duty.ScheduleID); !errors.Is(err, schedule.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestNewsDutiesHaveNoScheduleAndKeepTheirResult(t *testing.T) {
	f := newDutyFixture(t)
	duty := f.posts()
	if duty, err := f.Set(t.Context(), "work", DutyChange{Duty: duty.Slug, When: OnNews}); err != nil || duty.When != OnNews || duty.ScheduleID != "" {
		t.Fatalf("%+v %v", duty, err)
	}
	if _, err := f.schedules.ViewTask(duty.ScheduleID); !errors.Is(err, schedule.ErrNotFound) {
		t.Fatal(err)
	}
	if err := f.Record(duty.Path, DutyResult{At: "2027-01-04T09:01:00Z", Outcome: "completed", Text: "Answered Ann."}); err != nil {
		t.Fatal(err)
	}
	f.restart()
	news, err := f.News()
	if err != nil || len(news) != 1 || news[0].Last == nil || news[0].Last.Text != "Answered Ann." {
		t.Fatalf("%+v %v", news, err)
	}
	if _, err := f.Pause(t.Context(), "work", duty.Slug, true); err != nil {
		t.Fatal(err)
	}
	if news, _ := f.News(); len(news) != 0 {
		t.Fatal(news)
	}
	if err := f.Remove(t.Context(), "work", duty.Slug); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(f.root, "duties.json")); strings.Contains(string(data), "Ann") {
		t.Fatal("the result outlived the duty")
	}
}

func TestEveryStarterCanBeTurnedOn(t *testing.T) {
	f := newDutyFixture(t)
	starters, err := Starters()
	if err != nil || len(starters) != 2 {
		t.Fatal(starters, err)
	}
	for _, starter := range starters {
		if found, err := StarterFor(starter.Title); err != nil || found.Slug != starter.Slug || starter.Advice == "" {
			t.Fatalf("%+v %v", found, err)
		}
		topic, err := f.service.Create(t.Context(), starter.Title)
		if err != nil {
			t.Fatal(err)
		}
		for _, suggested := range starter.Duties {
			change := DutyChange{Title: suggested.Title, When: suggested.When, Instructions: suggested.Instructions, AskFirst: &suggested.AskFirst}
			if suggested.When == OnSchedule {
				change.Schedule = "DTSTART;TZID=Asia/Tokyo:20270104T" + strings.ReplaceAll(suggested.At, ":", "") + "00\nRRULE:" + suggested.Repeat
			}
			duty, err := f.Set(t.Context(), topic.Slug, change)
			if err != nil || duty.Problem != "" || duty.AskFirst != suggested.AskFirst || (duty.NextRun != "") != (suggested.When == OnSchedule) {
				t.Errorf("%s, %s: %+v %v", starter.Title, suggested.Title, duty, err)
			}
		}
	}
}

// The main chat is no topic, but its duties are kept, changed and paused like any others.
func TestTheMainChatHasDuties(t *testing.T) {
	f := newDutyFixture(t)
	if _, err := f.Set(t.Context(), MainChat, DutyChange{Title: "Morning", When: OnSchedule, Schedule: mondays, Instructions: "Say what today brings."}); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a Host without a main chat took a duty for it", err)
	}
	const main = "11111111-1111-4111-8111-111111111111"
	f.Main = func() string { return main }
	duty, err := f.Set(t.Context(), MainChat, DutyChange{Title: "Morning", When: OnSchedule, Schedule: mondays, Instructions: "Say what today brings."})
	if err != nil || duty.Path != "me/duties/morning.md" || duty.Topic != MainChat || duty.Problem != "" || duty.NextRun == "" {
		t.Fatalf("%+v %v", duty, err)
	}
	if entry := f.entry(duty); entry.SessionID != main || entry.Topic != "" || entry.Duty != duty.Path {
		t.Fatalf("%+v", entry)
	}
	off := false
	if _, err := f.schedules.EditTask(t.Context(), "", schedule.EditRequest{ID: duty.ScheduleID, Action: "update", Patch: &schedule.Patch{Active: &off}}); err != nil {
		t.Fatal(err)
	}
	f.stop()
	f.open()
	f.Main = func() string { return main }
	if err := f.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rows, err := f.List(MainChat); err != nil || len(rows) != 1 || !rows[0].Paused || rows[0].Problem != "" || f.entry(duty).Status != "paused" {
		t.Fatalf("%+v %v", rows, err)
	}
	if topic, err := f.service.Create(t.Context(), "Main"); err != nil || topic.Slug != "main-2" {
		t.Fatalf("%+v %v", topic, err)
	}
	if err := f.Remove(t.Context(), MainChat, "morning"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.schedules.ViewTask(duty.ScheduleID); !errors.Is(err, schedule.ErrNotFound) {
		t.Fatal(err)
	}
}
