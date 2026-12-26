package host

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/harness/agent"
	"kami/harness/agentpreset"
	"kami/harness/assembly"
	"kami/harness/jobs"
	"kami/harness/memory"
	"kami/harness/schedule"
	sessionformat "kami/harness/session"
	"kami/internal/board"
	"kami/internal/hostruntime"
	"kami/internal/topics"
)

// mannersModel is the model of every chat and of the background Agent. An answer to
// "Think about it" takes until the test lets it go.
type mannersModel struct {
	mu         sync.Mutex
	background []any
	chat       map[string][]any // by a part of the latest message
	reminded   []string         // requests of a scheduled turn
	latest     string           // request of any other turn of a chat
	thinking   chan struct{}
}

func (m *mannersModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := string(raw)
	last := func(part string) int { return strings.LastIndex(body, part) }
	if strings.Contains(body, "Summarize the conversation ABOVE") {
		backgroundResponse(w, backgroundText("Summary."))
		return
	}
	m.mu.Lock()
	answer := backgroundText("Noted.")
	if strings.Contains(body, `"background_progress"`) {
		if m.background != nil {
			answer, m.background = m.background, nil
		}
		m.mu.Unlock()
		backgroundResponse(w, answer)
		return
	}
	found, at := "", -1
	for part := range m.chat {
		if i := last(part); i > at && i > last("What is on today?") {
			found, at = part, i
		}
	}
	if at > last(`"function_call_output"`) {
		answer = m.chat[found]
	}
	if found == "[SCHEDULE REMINDER" {
		m.reminded = append(m.reminded, body)
	} else {
		m.latest = body
	}
	m.mu.Unlock()
	if last("Think about it") > last("[SCHEDULE REMINDER") && last("Think about it") > last("FLIGHT_NEWS") && last("Think about it") > last("What is on today?") {
		<-m.thinking
	}
	backgroundResponse(w, answer)
}

func (m *mannersModel) scheduled() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.reminded)
}

// openMannersDesk is openMemoryDesk with duties, as the Host wires them.
func openMannersDesk(t *testing.T, root, main, model string) *messageDesk {
	t.Helper()
	d, _ := openMemoryDesk(t, root, main, model)
	d.native.Schedule.SetSessionTargetCheck(d.native.ValidateScheduleDestination)
	duties, err := topics.NewDuties(d.topics, d.native.Schedule, filepath.Join(root, ".dsh", "storages", "duties.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	d.duties, d.b.duties = duties, duties
	d.b.serveMainDuties()
	d.b.lull = 1500 * time.Millisecond
	build := d.native.Build
	d.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err == nil {
			runtime.Factory.LocalToolSource = func(context.Context, string) ([]agent.Tool, error) {
				return topicTools(d.topics, duties, agentpreset.Selection{}), nil
			}
			committed := runtime.TurnCommitted
			runtime.TurnCommitted = func(events []sessionformat.Event) { committed(events); recordDuties(duties, id, events) }
		}
		return runtime, err
	}
	d.turn(t, true)
	return d
}

func (d *messageDesk) say(t *testing.T, chat, text string) {
	t.Helper()
	runtime, open := d.native.Session(chat)
	if !open {
		var err error
		if runtime, err = d.native.Activate(t.Context(), chat, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runtime.SubmitText(t.Context(), text); err != nil {
		t.Fatal(err)
	}
}

func (d *messageDesk) idle(t *testing.T, chat string) {
	t.Helper()
	eventually(t, "the chat rests", func() bool {
		runtime, ok := d.native.Session(chat)
		if !ok {
			return true
		}
		activity, err := runtime.Activity()
		return err == nil && activity.Idle
	})
}

func journal(t *testing.T, d *messageDesk, chat string) []sessionformat.Event {
	t.Helper()
	artifact, err := d.native.SessionArtifact(t.Context(), chat)
	if err != nil {
		t.Fatal(err)
	}
	return artifact.Events
}

// The owner asks for a morning message in the main chat. It comes there, but not between
// their words, after a look at their accounts and with the mutes of every topic. The next
// one has nothing left to say, and says nothing.
func TestAMorningMessageKnowsWhenToStayQuiet(t *testing.T) {
	model := &mannersModel{thinking: make(chan struct{}), chat: map[string][]any{}}
	backend := httptest.NewServer(model)
	t.Cleanup(backend.Close)
	d := openMannersDesk(t, t.TempDir(), uuid.NewString(), backend.URL)
	var mu sync.Mutex
	var refreshed []time.Time
	d.b.copies = copiesFunc(func([]string) { mu.Lock(); refreshed = append(refreshed, time.Now()); mu.Unlock() })
	if _, _, err := d.folder.Save(t.Context(), memory.Note{Place: "topics/travel", Type: "Preference", Title: "Fares", Body: "inferred: QUIET_FARES"}, memory.Source{By: "kami"}); err != nil {
		t.Fatal(err)
	}

	due := time.Now().UTC().Add(4 * time.Second)
	rule := "DTSTART:" + due.Format("20060102T150405") + "Z\nRRULE:FREQ=DAILY"
	model.chat["every morning"] = backgroundCall("topics", map[string]any{"action": "set_duty", "slug": "main", "title": "Morning", "when": "schedule", "rrule": rule, "instructions": "Say what today brings."})
	model.chat["[SCHEDULE REMINDER"] = backgroundText("You have one meeting.")
	d.say(t, d.main, "Tell me every morning what the day brings.")
	d.idle(t, d.main)
	duties, err := d.duties.List(topics.MainChat)
	if err != nil || len(duties) != 1 || duties[0].Path != "me/duties/morning.md" || duties[0].Problem != "" || duties[0].NextRun == "" {
		t.Fatalf("%+v %v", duties, err)
	}

	d.say(t, d.main, "Think about it.")
	time.Sleep(time.Until(due.Add(1500 * time.Millisecond)))
	if len(model.scheduled()) != 0 || strings.Contains(string(mustJSON(journal(t, d, d.main))), "[SCHEDULE REMINDER") {
		t.Fatal("the morning message came while Kami was answering")
	}
	mu.Lock()
	early := len(refreshed)
	mu.Unlock()
	if early != 0 {
		t.Fatal("the accounts were read before the message could come")
	}
	close(model.thinking)
	d.idle(t, d.main)
	ended := exchangeEnd(journal(t, d, d.main))
	last := func() *topics.DutyResult {
		duties, err := d.duties.List(topics.MainChat)
		if err != nil {
			t.Fatal(err)
		}
		return duties[0].Last
	}
	eventually(t, "the morning message is there", func() bool { return last() != nil })
	if got := last(); got.SessionID != d.main || got.Text != "You have one meeting." {
		t.Fatalf("%+v", got)
	}
	events := journal(t, d, d.main)
	i := slices.IndexFunc(events, func(e sessionformat.Event) bool {
		return e.Type == "user/message" && strings.Contains(string(e.Data), "[SCHEDULE REMINDER")
	})
	came := time.UnixMilli(events[i].Time)
	if came.Sub(ended) < d.b.lull {
		t.Fatalf("it came %v after the owner's exchange", came.Sub(ended))
	}
	mu.Lock()
	if len(refreshed) == 0 || refreshed[0].After(came) {
		t.Fatalf("the accounts were not read before it: %v, %v", refreshed, came)
	}
	mu.Unlock()
	asked := model.scheduled()
	if !strings.Contains(asked[0], "QUIET_FARES") || !strings.Contains(asked[0], "finish without writing anything") {
		t.Fatal("the morning message does not know what is muted")
	}

	// Nothing to say is a normal end: no bubble and no notice.
	before, notices := len(d.replies(t, d.main)), len(d.noticed())
	model.mu.Lock()
	model.chat["[SCHEDULE REMINDER"] = backgroundText("")
	model.mu.Unlock()
	d.b.lull = 0
	message := "[SCHEDULE REMINDER]\nschedule_id_json: \"" + duties[0].ScheduleID + "\"\nduty_note: \"me/duties/morning.md\""
	if _, err := d.native.DeliverSchedule(t.Context(), d.main, message); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the empty run is recorded", func() bool { return last().Text == "" })
	if last().Outcome != "completed" || len(d.replies(t, d.main)) != before || len(d.noticed()) != notices {
		t.Fatalf("%+v, replies %v", last(), d.replies(t, d.main))
	}
	// The owner's own question does not get the rules of a topic it is not about.
	d.say(t, d.main, "What is on today?")
	d.idle(t, d.main)
	model.mu.Lock()
	latest := model.latest
	model.mu.Unlock()
	if !strings.Contains(latest, "What is on today?") || strings.Contains(latest, "QUIET_FARES") {
		t.Fatal("the rules of the morning message stayed")
	}

	if paused, err := d.duties.Pause(t.Context(), topics.MainChat, "morning", true); err != nil || !paused.Paused || paused.NextRun != "" {
		t.Fatalf("%+v %v", paused, err)
	}
	if rows, err := d.duties.Topics(true); err != nil || slices.ContainsFunc(rows, func(row topics.TopicDuties) bool { return row.Slug == topics.MainChat }) {
		t.Fatalf("clients are told of a topic that is none: %+v %v", rows, err)
	}
}

// What the background Agent has to say waits for the answer that is being written, and if
// it is not urgent also for a pause.
func TestNoMessageLandsInTheMiddleOfAnExchange(t *testing.T) {
	for _, important := range []bool{true, false} {
		model := &mannersModel{thinking: make(chan struct{}), chat: map[string][]any{}}
		backend := httptest.NewServer(model)
		t.Cleanup(backend.Close)
		d := openMannersDesk(t, t.TempDir(), uuid.NewString(), backend.URL)
		d.say(t, d.main, "Think about it.")
		run := func() {
			model.mu.Lock()
			model.background = backgroundCall("message_owner", ownerMessage("FLIGHT_NEWS", map[string]any{"important": important}))
			model.mu.Unlock()
			d.run(t, backgroundText(""))
		}
		run()
		time.Sleep(300 * time.Millisecond)
		runtime, _ := d.native.Session(d.main)
		if _, inbox, err := runtime.Conversation(); err != nil || len(inbox.NextTurn)+len(inbox.NextStep) != 0 || len(d.relays(t, d.main)) != 0 {
			t.Fatalf("it is in the chat already: %+v %v", inbox, err)
		}
		close(model.thinking)
		d.arrived(t)
		in, events := d.relays(t, d.main), journal(t, d, d.main)
		if len(in) != 1 || in[0].reply == 0 {
			t.Fatalf("%+v", in)
		}
		waited := time.UnixMilli(events[in[0].seq].Time).Sub(exchangeEnd(events[:in[0].seq]))
		if important == (waited >= d.b.lull) {
			t.Fatalf("important %v came after %v", important, waited)
		}
	}
}

type heldJobs struct {
	assembly.NativeBuilder
	jobs *jobs.Registry
}

func (b heldJobs) BuildNative(ctx context.Context, id assembly.NativeRuntimeIdentity, cwd string) (assembly.Resources, error) {
	resources, err := b.NativeBuilder.BuildNative(ctx, id, cwd)
	resources.Jobs = b.jobs
	return resources, err
}

// A command that runs in the background for hours is not an exchange, and neither is a
// turn that a stop cut off. A duty of the chat comes all the same.
func TestADutyDoesNotWaitForABackgroundJob(t *testing.T) {
	model := &mannersModel{thinking: make(chan struct{}), chat: map[string][]any{"[SCHEDULE REMINDER": backgroundText("You have one meeting.")}}
	backend := httptest.NewServer(model)
	t.Cleanup(backend.Close)
	d := openMannersDesk(t, t.TempDir(), uuid.NewString(), backend.URL)
	registry, err := jobs.New(context.Background(), 2, 1024, nil)
	if err != nil {
		t.Fatal(err)
	}
	build := d.native.Build
	d.native.Build = func(id string, resume bool) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, resume)
		if err == nil && id == d.main {
			runtime.Factory.Builder = heldJobs{runtime.Factory.Builder, registry}
		}
		return runtime, err
	}
	runtime, err := d.native.Activate(t.Context(), d.main, true)
	if err != nil {
		t.Fatal(err)
	}
	d.say(t, d.main, "Think about it.")
	eventually(t, "the turn is open", func() bool { return runtime.OpenTurn() != 0 })
	runtime.Abort()
	_ = d.native.StopSession(t.Context(), d.main) // It tells of the turn that was cut off.
	if runtime, err = d.native.Activate(t.Context(), d.main, true); err != nil {
		t.Fatal(err)
	}
	job, err := registry.Start("shell", "a long download", func(ctx context.Context, _ func([]byte)) (int, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.MarkVisible(job.ID); err != nil {
		t.Fatal(err)
	}
	if activity, err := runtime.Activity(); err != nil || activity.Idle {
		t.Fatalf("the job does not run: %+v %v", activity, err)
	}
	due := time.Now().UTC().Add(2 * time.Second)
	if _, err := d.duties.Set(t.Context(), topics.MainChat, topics.DutyChange{Title: "Morning", When: topics.OnSchedule, Schedule: "DTSTART:" + due.Format("20060102T150405") + "Z\nRRULE:FREQ=DAILY", Instructions: "Say what today brings."}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the morning message is there", func() bool {
		rows, err := d.duties.List(topics.MainChat)
		return err == nil && len(rows) == 1 && rows[0].Last != nil && rows[0].Last.Text == "You have one meeting."
	})
	if activity, err := runtime.Activity(); err != nil || activity.Idle {
		t.Fatalf("the job ended before the message: %+v %v", activity, err)
	}
}

func TestFirstWeekTipsLeaveOutWhatIsKnown(t *testing.T) {
	model := &mannersModel{thinking: make(chan struct{}), chat: map[string][]any{}}
	backend := httptest.NewServer(model)
	t.Cleanup(backend.Close)
	root := t.TempDir()
	d := openMannersDesk(t, root, uuid.NewString(), backend.URL)
	pages, err := board.Open(filepath.Join(root, "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.b.pages = pages
	tips := func(now time.Time) string {
		sections := d.b.firstWeekTips(t.Context(), d.main, now)
		if len(sections) == 0 {
			return ""
		}
		return sections[0].Text
	}
	if got := tips(time.Now()); !strings.Contains(got, "Travel or Work") || !strings.Contains(got, "every morning") || !strings.Contains(got, "Goals page") {
		t.Fatal(got)
	}
	d.say(t, d.topic(t, "travel").SessionID, "I like trains.")
	d.idle(t, d.topic(t, "travel").SessionID)
	if _, err := d.duties.Set(t.Context(), topics.MainChat, topics.DutyChange{Title: "Evening", When: topics.OnSchedule, Schedule: "DTSTART:20990105T190000Z\nRRULE:FREQ=DAILY", Instructions: "Sum up the day."}); err != nil {
		t.Fatal(err)
	}
	// Kami's own schedule and that of a duty say nothing about the owner. A reminder that they
	// made on the Tasks page does, also if it is for a chat that Kami made one for.
	d.native.Schedule.SetDestinationCreator(func(context.Context, string, schedule.TargetCreate, string) error { return nil }) // None is due here.
	hour := int64(3600)
	reminder := schedule.CreateRequest{Title: "Water", Prompt: "Water the plants.", Timing: schedule.Timing{Kind: "after", AfterSeconds: &hour}, Target: &schedule.Target{Kind: "session", SessionID: d.main}}
	if _, err := d.native.Schedule.CreateTask(t.Context(), d.main, reminder); err != nil {
		t.Fatal(err)
	}
	if got := tips(time.Now()); !strings.Contains(got, "Reminders and tasks") {
		t.Fatal(got)
	}
	for _, target := range []*schedule.Target{reminder.Target, {Kind: "new"}} {
		reminder.Target = target
		made, err := d.native.Schedule.CreateTask(t.Context(), "", reminder) // as the Tasks page does
		if err != nil {
			t.Fatal(err)
		}
		if got := tips(time.Now()); strings.Contains(got, "Reminders and tasks") {
			t.Fatal(got)
		}
		if _, err := d.native.Schedule.EditTask(t.Context(), "", schedule.EditRequest{ID: made.Record.ID, Action: "delete"}); err != nil {
			t.Fatal(err)
		}
	}
	title := "Learn Portuguese"
	if _, err := pages.CreateGoal(board.GoalChange{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if got := tips(time.Now()); strings.Contains(got, "Travel or Work") || strings.Contains(got, "every morning") || strings.Contains(got, "Goals page") || !strings.Contains(got, "Small apps") {
		t.Fatal(got)
	}
	if got := tips(time.Now().Add(8 * 24 * time.Hour)); got != "" {
		t.Fatal(got)
	}
	fewer := "fewer"
	if err := pages.Configure(board.Settings{CheckIns: &fewer}); err != nil {
		t.Fatal(err)
	}
	if got := tips(time.Now()); got != "" {
		t.Fatal(got)
	}
}

// A news duty of the main chat is told there, and that message is its result.
func TestANewsDutyOfTheMainChat(t *testing.T) {
	d := newMessageDesk(t)
	if err := d.b.service.Configure(false, d.main); err != nil {
		t.Fatal(err)
	}
	d.b.settings.Store(&backgroundSettings{Enabled: true, MainSessionID: d.main})
	d.b.serveMainDuties()
	duty := d.news(t, topics.MainChat, "Parcels", false)
	d.run(t, backgroundCall("message_owner", ownerMessage("The parcel is here.", map[string]any{"duty": duty.Path})))
	d.arrived(t)
	rows, err := d.duties.List(topics.MainChat)
	if err != nil || len(rows) != 1 || rows[0].Last == nil || rows[0].Last.SessionID != d.main || rows[0].Last.Text != "Noted." || len(d.relays(t, d.main)) != 1 {
		t.Fatalf("%+v %v", rows, err)
	}
}
