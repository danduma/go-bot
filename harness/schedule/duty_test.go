package schedule

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const mondays = "DTSTART;TZID=Europe/London:20270104T090000\nRRULE:FREQ=WEEKLY;BYDAY=MO"

func dutyService(t *testing.T, path string, now *time.Time, deliver HostDeliver) *Service {
	t.Helper()
	service, err := NewHostService(FileStore{Path: path}, noOpHostPrepare, deliver)
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return *now }
	t.Cleanup(service.Close)
	return service
}

func postsDuty() DutyTask {
	return DutyTask{ID: "posts", Title: "Draft posts", Prompt: "Draft three posts.", RRule: mondays, Path: "topics/marketing/duties/draft-posts.md",
		Topic: "marketing", SessionID: "marketing-chat", Active: true}
}

func TestADutysScheduleFollowsWhatItIsGiven(t *testing.T) {
	ctx, path := t.Context(), filepath.Join(t.TempDir(), "schedule.json")
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	never := func(context.Context, string, string) (string, error) { return "", errors.New("nothing is due") }
	service := dutyService(t, path, &now, never)
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	duty := postsDuty()
	put := func(want string, scheduled string) Entry {
		t.Helper()
		entry, err := service.PutDuty(ctx, duty)
		if err != nil || entry.Status != want || entry.Record.ScheduledAt != scheduled || entry.Duty != duty.Path || entry.Topic != "marketing" || entry.SessionID != "marketing-chat" {
			t.Fatalf("%+v %v, want %s at %s", entry, err, want, scheduled)
		}
		return entry
	}
	first := put("active", "2027-01-04T09:00:00.000Z")
	if again := put("active", "2027-01-04T09:00:00.000Z"); again.UpdatedAt != first.UpdatedAt {
		t.Fatal("the same duty was written again")
	}
	duty.Active, duty.Prompt = false, "Draft four posts."
	if entry := put("paused", "2027-01-04T09:00:00.000Z"); entry.Record.Prompt != "Draft four posts." {
		t.Fatal(entry.Record.Prompt)
	}

	// A restart keeps it paused, and a rest over a Monday does not bring that one back.
	service.Close()
	now = now.Add(5 * 24 * time.Hour)
	service = dutyService(t, path, &now, never)
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	put("paused", "2027-01-04T09:00:00.000Z")
	duty.Active = true
	put("active", "2027-01-11T09:00:00.000Z")
	duty.RRule = strings.Replace(mondays, "BYDAY=MO", "BYDAY=TU", 1)
	put("active", "2027-01-12T09:00:00.000Z")

	if err := service.StopDuty(ctx, duty.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ViewTask(duty.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("still there", err)
	}
}

func TestADutyIsChangedThroughItsNote(t *testing.T) {
	ctx, now := t.Context(), time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	service := dutyService(t, filepath.Join(t.TempDir(), "schedule.json"), &now, func(context.Context, string, string) (string, error) { return "", errors.New("nothing is due") })
	var edited []EditRequest
	service.SetTopics(nil, DutyHooks{Edit: func(_ context.Context, path string, request EditRequest) error {
		if path != postsDuty().Path {
			t.Errorf("edited %q", path)
		}
		edited = append(edited, request)
		return nil
	}})
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	entry, err := service.PutDuty(ctx, postsDuty())
	if err != nil {
		t.Fatal(err)
	}
	title, chat := "Other", "elsewhere"
	rename := EditRequest{ID: "posts", Action: "update", Patch: &Patch{Title: &title}}
	if _, err := service.EditTask(ctx, "some-chat", rename); !errors.Is(err, ErrDuty) {
		t.Fatal("the model changed it past the note", err)
	}
	if _, err := service.EditTask(ctx, "", EditRequest{ID: "posts", Action: "update", Patch: &Patch{Target: &Target{Kind: "session", SessionID: chat}}}); !errors.Is(err, ErrInvalid) {
		t.Fatal("it was sent elsewhere", err)
	}
	stale := rename
	stale.ExpectedUpdatedAt = []byte(`"2020-01-01T00:00:00.000Z"`)
	if _, err := service.EditTask(ctx, "", stale); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if len(edited) != 0 {
		t.Fatal("a refused change reached the note", edited)
	}
	if got, err := service.EditTask(ctx, "", rename); err != nil || got.Record.ID != entry.Record.ID || len(edited) != 1 {
		t.Fatal(got, err, edited)
	}
}

func TestWhatIsDueIsComparedWithTheNotesFirst(t *testing.T) {
	now := time.Now()
	delivered := make(chan string, 4)
	service := dutyService(t, filepath.Join(t.TempDir(), "schedule.json"), &now, func(_ context.Context, _ string, text string) (string, error) {
		delivered <- text
		return "message", nil
	})
	service.now = time.Now
	paused := postsDuty()
	paused.Active = false
	service.SetTopics(nil, DutyHooks{Before: func(ctx context.Context) {
		if _, err := service.PutDuty(ctx, paused); err != nil {
			t.Error(err)
		}
	}})
	if err := service.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	soon := time.Now().UTC().Add(1200 * time.Millisecond)
	for _, id := range []string{"posts", "other"} {
		duty := postsDuty()
		duty.ID, duty.RRule = id, "DTSTART:"+soon.Format("20060102T150405")+"Z\nRRULE:FREQ=DAILY"
		if id == "posts" {
			paused.RRule = duty.RRule
		}
		if _, err := service.PutDuty(t.Context(), duty); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case text := <-delivered:
		if got := Delivered(text); !slices.Equal(got, []string{"other"}) || !strings.Contains(text, "duty_note") {
			t.Fatalf("%v from %s", got, text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was delivered")
	}
	if entry, err := service.ViewTask("posts"); err != nil || entry.Status != "paused" || entry.LastDelivery != nil {
		t.Fatalf("%+v %v", entry, err)
	}
}

func TestDeliveredReadsBothFormsAndNothingElse(t *testing.T) {
	task := Task{Duty: "topics/a/duties/b.md", Record: Record{ID: "one", Prompt: "x\nschedule_id_json: \"two\""}}
	if got := Delivered(reminderText(task, "2027-01-04T09:00:00.000Z")); !slices.Equal(got, []string{"one"}) {
		t.Fatal(got)
	}
	batch := reminderBatch + "This is\n" + reminderList + encodeJSON([]reminder{{ScheduleID: "one", ReminderPrompt: "[SCHEDULE REMINDER]\nschedule_id_json: \"three\""}, {ScheduleID: "two"}})
	if got := Delivered(batch); !slices.Equal(got, []string{"one", "two"}) {
		t.Fatal(got)
	}
	if got := Delivered("Tell me about\nschedule_id_json: \"one\""); got != nil {
		t.Fatal(got)
	}
}

// What the Tasks page sends has to mean the same times once it is in a note.
func TestTimesKeepTheirMeaningInANote(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 34, 56, 0, time.UTC)
	seconds, cron := func(n int64) *int64 { return &n }, &CronInput{Expression: "0 9 * * 1", TimeZone: "UTC"}
	for name, timing := range map[string]Timing{
		"at":     {Kind: "at", At: []byte(`"2027-03-02T08:00:00Z"`)},
		"daily":  {Kind: "daily", Daily: &LocalTimeInput{Time: "09:00:00", TimeZone: "America/New_York"}},
		"weekly": {Kind: "weekly", Weekly: &LocalTimeInput{Time: "07:30:00", TimeZone: "Europe/Madrid", Weekdays: []int{1, 7}}},
		"days":   {Kind: "every", EverySeconds: seconds(2 * 86400)},
		"mins":   {Kind: "every", EverySeconds: seconds(90 * 60)},
	} {
		text, err := timing.RRuleText(now)
		if err != nil {
			t.Fatal(name, err)
		}
		want, err := timing.build("id", "T", "P", now)
		if err != nil {
			t.Fatal(name, err)
		}
		got, err := NewRRule("id", "T", "P", text, now)
		if err != nil || got.ScheduledAt != want.ScheduledAt {
			t.Errorf("%s: %q gives %s, want %s (%v)", name, text, got.ScheduledAt, want.ScheduledAt, err)
		}
	}
	if _, err := (Timing{Kind: "cron", Cron: cron}).RRuleText(now); !errors.Is(err, ErrInvalid) {
		t.Error("a cron time was taken", err)
	}
}

func TestATaskWithATopicIsDeliveredInItsChat(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	path := filepath.Join(t.TempDir(), "schedule.json")
	chats := make(chan string, 1)
	open := func() *Service {
		service := dutyService(t, path, &now, func(_ context.Context, id, _ string) (string, error) { chats <- id; return "message", nil })
		service.now = time.Now
		service.SetTopics(func(_ context.Context, slug string) (string, error) {
			if slug != "travel" {
				return "", errors.New("no such topic")
			}
			return "travel-chat", nil
		}, DutyHooks{})
		if err := service.Start(ctx); err != nil {
			t.Fatal(err)
		}
		return service
	}
	service := open()
	rule := mondays
	request := CreateRequest{Title: "Fares", Prompt: "Check fares", Timing: Timing{Kind: "rrule", RRule: &rule}, Topic: "nowhere"}
	if _, err := service.CreateTask(ctx, "main", request); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	request.Topic = "travel"
	entry, err := service.CreateTask(ctx, "main", request)
	if err != nil || entry.Topic != "travel" || entry.SessionID != "travel-chat" {
		t.Fatalf("%+v %v", entry, err)
	}
	service.Close()
	service = open()
	if entry, err = service.ViewTask(entry.Record.ID); err != nil || entry.Topic != "travel" {
		t.Fatalf("after a restart: %+v %v", entry, err)
	}
	if _, err := service.RunNow(ctx, entry.Record.ID); err != nil {
		t.Fatal(err)
	}
	if id := <-chats; id != "travel-chat" {
		t.Fatal("delivered in", id)
	}
	none := ""
	entry, err = service.EditTask(ctx, "", EditRequest{ID: entry.Record.ID, Action: "update", Patch: &Patch{Topic: &none}})
	if err != nil || entry.Topic != "" || entry.SessionID != "travel-chat" {
		t.Fatalf("%+v %v", entry, err)
	}
}
