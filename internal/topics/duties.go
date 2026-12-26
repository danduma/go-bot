package topics

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"kami/harness/clock"
	"kami/harness/failure"
	"kami/harness/memory"
	"kami/harness/schedule"
	"kami/internal/localstate"
)

const (
	keyWhen     = "x-when"
	keySchedule = "x-schedule"
	keyAskFirst = "x-ask-first"

	OnSchedule = "schedule"
	OnNews     = "news"

	// MainChat stands where a duty names its topic, for the duties of the main chat, such
	// as a morning message. No topic gets this slug.
	MainChat = "main"
)

// Duty is work that Kami does in a topic without being asked each time. Its note in the
// topic's folder is the truth; its schedule follows the note.
type Duty struct {
	Path         string `json:"path"`
	Topic        string `json:"topic"`
	Slug         string `json:"slug"`
	Title        string `json:"title"`
	When         string `json:"when"`
	Schedule     string `json:"schedule,omitempty"`
	Instructions string `json:"instructions"`
	Paused       bool   `json:"paused"`
	// AskFirst has every change that cannot be undone wait for the owner's button, also
	// where a connection allows changes without asking.
	AskFirst   bool   `json:"askFirst"`
	ScheduleID string `json:"scheduleId,omitempty"`
	NextRun    string `json:"nextRun,omitempty"`
	// Problem says why the duty does not run although it should.
	Problem string      `json:"problem,omitempty"`
	Last    *DutyResult `json:"lastResult,omitempty"`
}

// DutyResult is what came of a duty the last time.
type DutyResult struct {
	At        string `json:"at"`
	Outcome   string `json:"outcome"` // completed or failed
	SessionID string `json:"sessionId,omitempty"`
	MessageID string `json:"messageId,omitempty"`
	Seq       uint64 `json:"seq,omitempty"`
	Text      string `json:"text,omitempty"`
	Error     string `json:"error,omitempty"`
}

// TopicDuties is a topic with its duties, as its header shows them.
type TopicDuties struct {
	Topic
	Duties []Duty `json:"duties"`
}

// Duties keeps the schedules of all duties as their notes say.
type Duties struct {
	topics    *Service
	schedules *schedule.Service
	statePath string
	publish   func(Topic)

	// The Host sets these before the schedules start; without Main there are no duties of
	// the main chat. Main gives that chat, Refresh brings the connected accounts up to date
	// before one of its duties runs, and Rests is as in schedule.DutyHooks.
	Main    func() string
	Refresh func(context.Context)
	Rests   func(sessionID string) time.Time

	syncing sync.Mutex // one comparison of notes and schedules at a time
	wake    chan func()

	mu       sync.Mutex // the rest; nothing else is locked or called while it is held
	paths    map[string]string
	problems map[string]string
	results  map[string]DutyResult
	seen     map[string]Duty // as the notes were when they were last compared
}

// NewDuties connects the notes with the schedules. Call it before the schedules start.
// Publish is told when a topic's duties or their results change.
func NewDuties(service *Service, schedules *schedule.Service, statePath string, publish func(Topic)) (*Duties, error) {
	d := &Duties{topics: service, schedules: schedules, statePath: statePath, publish: publish, wake: make(chan func(), 1),
		paths: map[string]string{}, problems: map[string]string{}, results: map[string]DutyResult{}, seen: map[string]Duty{}}
	data, err := os.ReadFile(statePath)
	if err == nil {
		err = json.Unmarshal(data, &d.results)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read the results of duties: %w", err)
	}
	service.folder.Changed = d.changed
	schedules.SetTopics(func(_ context.Context, slug string) (string, error) {
		topic, err := service.Active(slug)
		return topic.SessionID, err
	}, schedule.DutyHooks{
		Before: func(ctx context.Context) {
			if err := d.Sync(ctx); err != nil && ctx.Err() == nil {
				slog.Error("bring the duties in line with their notes", "error", err)
			}
			d.refreshForMain(ctx)
		},
		Edit:  d.editSchedule,
		Rests: d.rests,
	})
	return d, nil
}

func (d *Duties) rests(sessionID string) time.Time {
	if d.Rests == nil {
		return time.Time{}
	}
	return d.Rests(sessionID)
}

// refreshForMain runs before what is due is delivered. A message in the main chat must not
// tell of something that the owner has dealt with since the last look at their accounts.
func (d *Duties) refreshForMain(ctx context.Context) {
	if d.Refresh == nil {
		return
	}
	catalog, err := d.schedules.Catalog()
	if err != nil {
		return // The delivery finds the same.
	}
	now := clock.Now()
	if slices.ContainsFunc(catalog, func(entry schedule.Entry) bool {
		at, err := time.Parse(time.RFC3339Nano, entry.Record.ScheduledAt)
		return strings.HasPrefix(entry.Duty, schedule.MainDuties) && entry.Status == "active" && err == nil && !at.After(now) && !d.rests(entry.SessionID).After(now)
	}) {
		d.Refresh(ctx)
	}
}

// changed runs while the memory folder is locked. Simulated time waits for the work.
func (d *Duties) changed() {
	release := clock.Hold()
	select {
	case d.wake <- release:
	default:
		release()
	}
}

// Run follows changes of the notes, by whoever makes them, until the context ends.
func (d *Duties) Run(ctx context.Context) {
	d.changed()
	var again <-chan time.Time
	for {
		release := func() {}
		select {
		case <-ctx.Done():
			return
		case release = <-d.wake:
		case <-again:
		}
		again = nil
		if err := d.Sync(ctx); err != nil && ctx.Err() == nil {
			slog.Error("bring the duties in line with their notes", "error", err)
			failure.Report(ctx, err, "bringing the duties in line with their notes")
			again = time.After(time.Minute) // The disk may take writes again.
		}
		release()
	}
}

func dutyPath(name string) (topic, slug string, ok bool) {
	if name, ok := strings.CutPrefix(name, schedule.MainDuties); ok {
		return MainChat, strings.TrimSuffix(name, ".md"), name != "" && !strings.Contains(name, "/")
	}
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != "topics" || parts[2] != "duties" {
		return "", "", false
	}
	return parts[1], strings.TrimSuffix(parts[3], ".md"), true
}

// scheduleID stays the same for a note, so repeating an interrupted start or change
// cannot make a second schedule.
func scheduleID(path string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("kami-duty/"+path)).String()
}

func dutyOf(note memory.Note) (Duty, bool) {
	topic, slug, ok := dutyPath(note.Path)
	if !ok {
		return Duty{}, false
	}
	duty := Duty{Path: note.Path, Topic: topic, Slug: slug, Title: note.Title, When: note.Key(keyWhen), Schedule: note.Key(keySchedule),
		Instructions: cmp.Or(note.Text(), note.Description, note.Title), Paused: note.State != "" && note.State != "active",
		AskFirst: strings.EqualFold(note.Key(keyAskFirst), "true")}
	switch {
	case note.Broken:
		duty.Problem = "The front matter of its note cannot be read."
	case duty.When == OnSchedule && duty.Schedule == "":
		duty.Problem = "Its note does not say at what times: x-schedule is missing."
	case duty.When != OnSchedule && duty.When != OnNews:
		duty.Problem = "Its note does not say when: x-when must be schedule or news."
	}
	if duty.When == OnSchedule {
		duty.ScheduleID = scheduleID(note.Path)
	}
	return duty, true
}

func (d *Duties) read() (duties []Duty, topics map[string]Topic, complete bool, err error) {
	notes, err := d.topics.folder.Notes()
	if notes == nil && err != nil {
		return nil, nil, false, err
	}
	complete = err == nil
	all, err := d.topics.List(true)
	if err != nil && len(all) == 0 {
		return nil, nil, false, err
	}
	topics = map[string]Topic{}
	for _, topic := range all {
		topics[topic.Slug] = topic
	}
	if d.Main != nil {
		topics[MainChat] = d.mainChat()
	}
	for _, note := range notes {
		duty, ok := dutyOf(note)
		if !ok {
			continue
		}
		if _, known := topics[duty.Topic]; !known && duty.Problem == "" {
			duty.Problem = "Its topic has no note that can be read."
		} else if duty.Topic == MainChat && topics[MainChat].SessionID == "" && duty.Problem == "" {
			duty.Problem = "The main chat has not started yet."
		}
		duties = append(duties, duty)
	}
	return duties, topics, complete, nil
}

func (d *Duties) mainChat() Topic {
	return Topic{Slug: MainChat, Title: "Main chat", SessionID: d.Main()}
}

// home is the topic that a duty is in, or the main chat.
func (d *Duties) home(slug string) (Topic, error) {
	if slug == MainChat && d.Main != nil {
		return d.mainChat(), nil
	}
	return d.topics.Get(slug)
}

// Sync creates, changes, pauses or removes the schedule of each duty to match its note.
// What is wrong with one note is kept as its problem and does not hold up the others.
func (d *Duties) Sync(ctx context.Context) error {
	d.syncing.Lock()
	defer d.syncing.Unlock()
	duties, topics, complete, err := d.read()
	if err != nil {
		return err
	}
	catalog, err := d.schedules.Catalog()
	if err != nil {
		return err
	}
	before := map[string]string{}
	for _, entry := range catalog {
		if entry.Duty != "" {
			before[entry.Duty] = entry.UpdatedAt
		}
	}
	touched, wanted := map[string]bool{}, map[string]bool{}
	paths, problems, seen := map[string]string{}, map[string]string{}, map[string]Duty{}
	var failed []error
	for _, duty := range duties {
		seen[duty.Path] = duty
		if duty.When == OnNews && duty.Problem == "" {
			continue
		}
		id := scheduleID(duty.Path)
		paths[id], wanted[duty.Path] = duty.Path, true
		if duty.Problem != "" {
			problems[duty.Path] = duty.Problem
			// Its history stays, for when the note can be followed again.
			if err := d.schedules.StopDuty(ctx, id, false); err != nil {
				failed = append(failed, err)
			}
			continue
		}
		topic, label := topics[duty.Topic], duty.Topic
		if label == MainChat {
			label = "" // As other tasks of the main chat.
		}
		entry, err := d.schedules.PutDuty(ctx, schedule.DutyTask{ID: id, Path: duty.Path, Topic: label, SessionID: topic.SessionID,
			Title: duty.Title, Prompt: duty.Instructions, RRule: duty.Schedule, Active: !duty.Paused && !topic.Archived})
		switch {
		case errors.Is(err, schedule.ErrUnavailable), ctx.Err() != nil:
			return errors.Join(err, ctx.Err())
		case err != nil:
			problems[duty.Path] = strings.TrimPrefix(err.Error(), schedule.ErrInvalid.Error()+"\n")
			if !errors.Is(err, schedule.ErrInvalid) {
				failed = append(failed, fmt.Errorf("schedule of %s: %w", duty.Path, err))
			}
			// A schedule that no longer says what the note says must not run.
			if err := d.schedules.StopDuty(ctx, id, false); err != nil {
				failed = append(failed, err)
			}
		case before[duty.Path] != entry.UpdatedAt:
			touched[duty.Topic] = true
		}
	}
	for path := range before {
		// A note may be missing only because the folder could not be read as a whole.
		if wanted[path] || !complete {
			continue
		}
		if err := d.schedules.StopDuty(ctx, scheduleID(path), true); err != nil {
			failed = append(failed, err)
			continue
		}
		topic, _, _ := dutyPath(path)
		touched[topic] = true
	}

	d.mu.Lock()
	for path, problem := range problems {
		if d.problems[path] != problem {
			slog.Warn("duty cannot run", "duty", path, "problem", problem)
			topic, _, _ := dutyPath(path)
			touched[topic] = true
		}
	}
	for path, duty := range seen {
		was, known := d.seen[path]
		if was != duty {
			touched[duty.Topic] = true
		}
		if known && duty.Paused && !was.Paused {
			slog.Info("duty.paused", "duty", path)
		}
	}
	for path, duty := range d.seen {
		if _, there := seen[path]; !there {
			touched[duty.Topic] = true
		}
	}
	d.paths, d.problems, d.seen = paths, problems, seen
	if complete {
		kept := maps.Clone(d.results)
		maps.DeleteFunc(kept, func(path string, _ DutyResult) bool { _, there := seen[path]; return !there })
		if len(kept) != len(d.results) {
			failed = append(failed, d.saveResults(kept))
		}
	}
	d.mu.Unlock()
	for slug := range touched {
		if topic, ok := topics[slug]; ok {
			d.published(topic)
		}
	}
	return errors.Join(failed...)
}

func (d *Duties) published(topic Topic) {
	if d.publish != nil && topic.Slug != MainChat { // Clients would take it for a topic.
		d.publish(topic)
	}
}

// saveResults runs with mu held.
func (d *Duties) saveResults(results map[string]DutyResult) error {
	data, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return err
	}
	if err := localstate.WritePrivate(d.statePath, append(data, '\n')); err != nil {
		return err
	}
	d.results = results
	return nil
}

// Topics lists the topics with their duties, without those of the main chat.
func (d *Duties) Topics(includeArchived bool) ([]TopicDuties, error) {
	rows, err := d.All(includeArchived)
	return slices.DeleteFunc(rows, func(row TopicDuties) bool { return row.Slug == MainChat }), err
}

// All is Topics with the main chat among them.
func (d *Duties) All(includeArchived bool) ([]TopicDuties, error) {
	duties, topics, _, err := d.read()
	if err != nil {
		return nil, err
	}
	if err := d.complete(duties); err != nil {
		return nil, err
	}
	rows := []TopicDuties{}
	for _, slug := range slices.Sorted(maps.Keys(topics)) {
		if topics[slug].Archived && !includeArchived {
			continue
		}
		row := TopicDuties{Topic: topics[slug], Duties: []Duty{}}
		for _, duty := range duties {
			if duty.Topic == slug {
				row.Duties = append(row.Duties, duty)
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// complete adds what the notes do not hold.
func (d *Duties) complete(duties []Duty) error {
	catalog, err := d.schedules.Catalog()
	if err != nil {
		return err
	}
	next := map[string]string{}
	for _, entry := range catalog {
		if entry.Duty != "" && entry.Status == "active" {
			next[entry.Duty] = entry.Record.ScheduledAt
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range duties {
		duty := &duties[i]
		duty.NextRun = next[duty.Path]
		duty.Problem = cmp.Or(duty.Problem, d.problems[duty.Path])
		if result, ok := d.results[duty.Path]; ok {
			duty.Last = &result
		}
	}
	return nil
}

// List gives the duties of one topic, also of an archived one.
func (d *Duties) List(slug string) ([]Duty, error) {
	rows, err := d.All(true)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.Slug == slug {
			return row.Duties, nil
		}
	}
	return nil, fmt.Errorf("topic %q: %w", slug, os.ErrNotExist)
}

// News lists the duties that the background Agent does when something comes in.
func (d *Duties) News() ([]Duty, error) {
	rows, err := d.All(false)
	if err != nil {
		return nil, err
	}
	news := []Duty{}
	for _, row := range rows {
		for _, duty := range row.Duties {
			if duty.When == OnNews && !duty.Paused && duty.Problem == "" {
				news = append(news, duty)
			}
		}
	}
	return news, nil
}

// find takes a duty's slug, path or title.
func (d *Duties) find(slug, name string) (Duty, error) {
	duties, err := d.List(slug)
	if err != nil {
		return Duty{}, err
	}
	name = strings.TrimSpace(name)
	for _, same := range []func(Duty) bool{
		func(duty Duty) bool { return duty.Slug == name || duty.Path == name },
		func(duty Duty) bool { return strings.EqualFold(duty.Title, name) },
	} {
		if at := slices.IndexFunc(duties, same); at >= 0 {
			return duties[at], nil
		}
	}
	return Duty{}, fmt.Errorf("duty %q in topic %q: %w", name, slug, os.ErrNotExist)
}

// DutyChange is a new duty, or what changes in one. Empty fields stay as they are.
type DutyChange struct {
	Duty         string // an existing one; without it a duty with the same title is changed
	Title        string
	When         string
	Schedule     string
	Instructions string
	AskFirst     *bool
	Paused       *bool
}

// Set writes the note of a duty and then makes its schedule.
func (d *Duties) Set(ctx context.Context, slug string, change DutyChange) (Duty, error) {
	topic, err := d.home(slug)
	if err != nil {
		return Duty{}, err
	}
	if topic.Archived {
		return Duty{}, fmt.Errorf("the topic %q is archived; its duties rest until it is brought back", topic.Title)
	}
	change.Title, change.Instructions = strings.TrimSpace(change.Title), strings.TrimSpace(change.Instructions)
	current, err := d.find(slug, cmp.Or(change.Duty, change.Title))
	if errors.Is(err, os.ErrNotExist) && change.Duty == "" {
		if change.Title == "" || change.Instructions == "" || change.When == "" {
			return Duty{}, errors.New("a new duty needs a title, instructions and when")
		}
		current, err = Duty{}, nil
	}
	if err != nil {
		return Duty{}, err
	}
	when := cmp.Or(change.When, current.When)
	switch when {
	case OnSchedule:
		if change.Schedule != "" || change.When != "" && current.When != OnSchedule {
			record, err := schedule.NewRRule("duty", cmp.Or(change.Title, current.Title), cmp.Or(change.Instructions, current.Instructions),
				cmp.Or(change.Schedule, current.Schedule), clock.Now())
			if err != nil {
				return Duty{}, errors.Join(schedule.ErrInvalid, err)
			}
			change.Schedule = record.RRule
		}
	case OnNews:
	default:
		return Duty{}, errors.New("a duty happens on a schedule or on news")
	}

	note := memory.Note{Path: current.Path, Type: "Duty", Title: change.Title, Body: change.Instructions}
	if current.Path == "" {
		note.Place, note.State = "topics/"+slug, "active"
		if slug == MainChat {
			note.Place = strings.TrimSuffix(schedule.MainDuties, "/")
		}
	}
	if change.Paused != nil {
		note.State = map[bool]string{true: "paused", false: "active"}[*change.Paused]
	}
	fields := map[string]any{keyWhen: when}
	if change.Schedule != "" {
		fields[keySchedule] = change.Schedule
	}
	if change.AskFirst != nil {
		fields[keyAskFirst] = *change.AskFirst
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if err := note.Set(key, fields[key]); err != nil {
			return Duty{}, err
		}
	}
	path, _, err := d.topics.folder.Save(ctx, note, memory.Source{By: "kami/topics"})
	if err != nil {
		return Duty{}, err
	}
	return d.follow(ctx, slug, path)
}

// follow brings the schedule in line with a note that was just written.
func (d *Duties) follow(ctx context.Context, slug, path string) (Duty, error) {
	if err := d.Sync(ctx); err != nil {
		return Duty{}, fmt.Errorf("the duty is saved in %s, but its schedule is not up to date yet: %w", path, err)
	}
	duty, err := d.find(slug, path)
	if err == nil {
		if topic, err := d.topics.Get(slug); err == nil {
			d.published(topic)
		}
	}
	return duty, err
}

// Pause stops a duty until it is resumed with false.
func (d *Duties) Pause(ctx context.Context, slug, name string, paused bool) (Duty, error) {
	duty, err := d.find(slug, name)
	if err != nil {
		return Duty{}, err
	}
	note := memory.Note{Path: duty.Path, State: map[bool]string{true: "paused", false: "active"}[paused]}
	if _, _, err := d.topics.folder.Save(ctx, note, memory.Source{By: "owner"}); err != nil {
		return Duty{}, err
	}
	return d.follow(ctx, slug, duty.Path)
}

// Remove deletes the note of a duty, and with it the schedule.
func (d *Duties) Remove(ctx context.Context, slug, name string) error {
	duty, err := d.find(slug, name)
	if err != nil {
		return err
	}
	if _, err := d.topics.folder.Forget(ctx, duty.Path, nil); err != nil {
		return err
	}
	if err := d.Sync(ctx); err != nil {
		return fmt.Errorf("the duty is removed, but its schedule is not yet: %w", err)
	}
	if topic, err := d.topics.Get(slug); err == nil {
		d.published(topic)
	}
	return nil
}

// editSchedule makes a change from the Tasks page in the note.
func (d *Duties) editSchedule(ctx context.Context, path string, request schedule.EditRequest) error {
	slug, name, ok := dutyPath(path)
	if !ok {
		return os.ErrNotExist
	}
	if request.Action == "delete" {
		return d.Remove(ctx, slug, name)
	}
	change := DutyChange{Duty: path}
	patch := request.Patch
	if patch.Title != nil {
		if change.Title = strings.TrimSpace(*patch.Title); change.Title == "" {
			return schedule.ErrInvalid
		}
	}
	if patch.Prompt != nil {
		if change.Instructions = strings.TrimSpace(*patch.Prompt); change.Instructions == "" {
			return schedule.ErrInvalid
		}
	}
	if patch.Timing != nil {
		times, err := patch.Timing.RRuleText(clock.Now())
		if err != nil {
			return err
		}
		change.Schedule = times
	}
	if patch.Active != nil {
		paused := !*patch.Active
		change.Paused = &paused
	}
	duty, err := d.Set(ctx, slug, change)
	if err == nil && duty.Problem != "" {
		err = errors.Join(schedule.ErrInvalid, errors.New(duty.Problem))
	}
	return err
}

// Reminded names the duties that a schedule message asks for.
func (d *Duties) Reminded(text string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var paths []string
	for _, id := range schedule.Delivered(text) {
		if path := d.paths[id]; path != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

// AskFirst reports whether one of these duties wants the owner asked before every change.
func (d *Duties) AskFirst(paths []string) bool {
	return slices.ContainsFunc(paths, func(path string) bool {
		note, err := d.topics.folder.Read(path)
		duty, _ := dutyOf(note)
		return err == nil && duty.AskFirst
	})
}

// Chat is the chat of the topic that all of these duties are in. It is empty if they are
// in several, or if their topic is gone.
func (d *Duties) Chat(paths []string) string {
	var slug string
	for _, path := range paths {
		topic, _, _ := dutyPath(path)
		if slug != "" && topic != slug {
			return ""
		}
		slug = topic
	}
	topic, err := d.topics.Get(slug)
	if err != nil {
		return ""
	}
	return topic.SessionID
}

const maxDutyResult = 2000

// Record keeps what came of a duty.
func (d *Duties) Record(path string, result DutyResult) error {
	slug, _, ok := dutyPath(path)
	if !ok {
		return fmt.Errorf("duty %q: %w", path, os.ErrNotExist)
	}
	if letters := []rune(result.Text); len(letters) > maxDutyResult {
		result.Text = string(letters[:maxDutyResult]) + "…"
	}
	d.mu.Lock()
	next := maps.Clone(d.results)
	next[path] = result
	err := d.saveResults(next)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	slog.Info("duty."+result.Outcome, "duty", path, "session", result.SessionID, "error", result.Error)
	if topic, err := d.topics.Get(slug); err == nil {
		d.published(topic)
	}
	return nil
}
