package memory

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newFolder(t *testing.T) *Folder {
	t.Helper()
	f := NewFolder(filepath.Join(t.TempDir(), "memory"))
	if err := f.Prepare(); err != nil {
		t.Fatal(err)
	}
	return f
}

var said = Source{By: "kami/test-model", Resource: "kami-session:11111111-2222-3333-4444-555555555555#7", Title: "Main chat, 2026-12-24"}

func save(t *testing.T, f *Folder, n Note) string {
	t.Helper()
	path, _, err := f.Save(t.Context(), n, said)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func contents(t *testing.T, f *Folder, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.Root(), path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func write(t *testing.T, f *Folder, path, text string) {
	t.Helper()
	full := filepath.Join(f.Root(), path)
	if err := errors.Join(os.MkdirAll(filepath.Dir(full), 0o700), os.WriteFile(full, []byte(text), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func contains(t *testing.T, text string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing in:\n%s", want, text)
		}
	}
}

func lacks(t *testing.T, text string, unwanted ...string) {
	t.Helper()
	for _, each := range unwanted {
		if strings.Contains(text, each) {
			t.Errorf("%q is still in:\n%s", each, text)
		}
	}
}

func TestAFirstStartMakesTheFolderAndALaterOneKeepsIt(t *testing.T) {
	f := newFolder(t)
	for path, want := range map[string]string{
		"AGENTS.md": "Earlier:", "CLAUDE.md": "@AGENTS.md", "me/core.md": "type: Profile", "me/preferences.md": "type: Preference",
		"index.md": `okf_version: "0.3"`, "log.md": "# ",
	} {
		contains(t, contents(t, f, path), want)
	}
	if sections, err := f.PromptSections(); err != nil || len(sections) != 0 {
		t.Fatalf("a new folder already tells the model %v, %v", sections, err)
	}
	write(t, f, "me/core.md", "The owner wrote this.")
	write(t, f, "AGENTS.md", "The owner's own guide.")
	if err := NewFolder(f.Root()).Prepare(); err != nil {
		t.Fatal(err)
	}
	if contents(t, f, "me/core.md") != "The owner wrote this." || contents(t, f, "AGENTS.md") != "The owner's own guide." {
		t.Fatal("a second start replaced the owner's files")
	}
}

const byHand = `---
# written by hand
type: Commitment
title: "Lisbon trip"
x-mood:   {happy: true, tags: [sun, "sea"]}
description: 'Lisbon, 12 to 16 March 2027.'
x-state: active
x-starts: 2027-03-12
x-ends: "2027-03-16"
resource: https://example.com/a?b=c#d
---

# Lisbon trip

Flights TP1022 and TP1019.  

Earlier: 5 to 9 March, until 2026-12-24.
`

func TestANoteReadAndWrittenIsUnchangedWithItsUnknownKeys(t *testing.T) {
	for _, text := range []string{byHand, strings.ReplaceAll(byHand, "\n", "\r\n"), "no front matter\n", "", "---\n---\n", "---\ntype: Note\n---"} {
		if got := string(ParseNote("a.md", []byte(text)).Bytes()); got != text {
			t.Errorf("%q became %q", text, got)
		}
	}
	f := newFolder(t)
	write(t, f, "commitments/lisbon.md", byHand)
	note, err := f.Read("commitments/lisbon.md")
	if err != nil || note.Title != "Lisbon trip" || note.Starts != "2027-03-12" || note.State != "active" {
		t.Fatalf("%+v %v", note, err)
	}
	// Saved again as it was read, it stays as it is, byte for byte.
	save(t, f, note)
	if got := contents(t, f, note.Path); got != byHand {
		t.Fatalf("saved without a change, it became:\n%s", got)
	}
	save(t, f, Note{Path: note.Path, Add: "Hotel Avenida is booked."})
	text := contents(t, f, note.Path)
	contains(t, text, "# written by hand", "x-mood:", "happy: true", "resource: https://example.com/a?b=c#d", "TP1022",
		"Hotel Avenida is booked.\n", "by: kami/test-model", said.Resource)
	if strings.Count(text, "# Lisbon trip") != 1 {
		t.Errorf("the heading is there twice:\n%s", text)
	}
}

func TestTheHostFillsInWhatTheModelDoesNotKnow(t *testing.T) {
	f := newFolder(t)
	path := save(t, f, Note{Type: "Commitment", Title: "Lisbon trip!", Starts: "2027-03-12", Ends: "2027-03-16", Kind: "away",
		Body: "Flights are booked. The hotel is not. Part of [Travel](../topics/travel/topic.md)."})
	if path != "commitments/2027-03-12-lisbon-trip.md" {
		t.Error(path)
	}
	today := time.Now().Format(time.DateOnly)
	note, err := f.Read(path)
	if err != nil || note.Description != "Flights are booked. The hotel is not. Part of Travel." || note.State != "active" {
		t.Errorf("%+v %v", note, err)
	}
	contains(t, contents(t, f, path), "x-created: \""+today+"\"", "by: kami/test-model", "at: \""+today[:4], "title: Main chat, 2026-12-24", "\n# Lisbon trip!\n")
	contains(t, contents(t, f, "index.md"), "[Lisbon trip!]("+path+")", "2027-03-12 to 2027-03-16", "Flights are booked.")
	contains(t, contents(t, f, "log.md"), "## "+today, "[Lisbon trip!]("+path+")")

	// A description that the Host has made follows the text; one that was given stays.
	save(t, f, Note{Path: path, Body: "Flights and hotel are booked. All done."})
	if note, _ = f.Read(path); note.Description != "Flights and hotel are booked. All done." {
		t.Error(note.Description)
	}
	save(t, f, Note{Path: path, Description: "Five days in Lisbon"})
	save(t, f, Note{Path: path, Body: "Moved to May."})
	if note, _ = f.Read(path); note.Description != "Five days in Lisbon" || note.Text() != "Moved to May." {
		t.Errorf("%+v", note)
	}
	if n := strings.Count(contents(t, f, path), said.Resource); n != 1 {
		t.Errorf("one message is named as a source %d times", n)
	}
}

func TestTheIndexShowsHowANoteBegins(t *testing.T) {
	long := strings.Repeat("Word after word. ", 11)
	for text, want := range map[string]string{
		"": "",
		"## Rule\n\n- Sister. Plays chess.\n\nMore.":              "Sister. Plays chess.",
		long + "This sentence goes beyond what fits in a line.":   strings.TrimSpace(long),
		strings.Repeat("字", 300):                                  strings.Repeat("字", 200) + "…",
		strings.Repeat("字", 150) + "。" + strings.Repeat("字", 150): strings.Repeat("字", 150) + "。",
	} {
		if got := summary(text); got != want {
			t.Errorf("%q gave %q", text, got)
		}
	}
}

func TestWhereANoteGoes(t *testing.T) {
	f := newFolder(t)
	for _, c := range []struct {
		note Note
		want string
	}{
		{Note{Type: "Person", Title: "Anna Müller", Body: "Sister."}, "people/anna-müller.md"},
		{Note{Type: "Profile", Title: "Work history", Body: "Carpenter."}, "me/work-history.md"},
		{Note{Place: "topics/travel", Title: "Night trains", Body: "Likes them."}, "topics/travel/night-trains.md"},
		{Note{Place: "/topics/Travel/", Title: "日本の旅", Body: "Maybe."}, "topics/travel/日本の旅.md"},
		{Note{Place: "topics/travel", Type: "Duty", Title: "Fares", Body: "Watch."}, "topics/travel/duties/fares.md"},
		{Note{Place: "topics/travel", Title: "🎉", Body: "Party."}, "topics/travel/note.md"},
		{Note{Path: "topics/travel/packing", Title: "Packing", Body: "Light."}, "topics/travel/packing.md"},
		{Note{Path: f.Root() + "/people/bob.md", Title: "Bob", Body: "Plumber."}, "people/bob.md"},
		{Note{Place: "me", Type: "Preference", Body: "Short answers."}, "me/preferences.md"},
		{Note{Place: "topics/travel", Type: "Preference", Body: "No fares."}, "topics/travel/preferences.md"},
	} {
		if got := save(t, f, c.note); got != c.want {
			t.Errorf("%+v went to %s", c.note, got)
		}
	}
	for _, path := range []string{"../outside.md", "/etc/passwd", "index.md", "log.md", "AGENTS.md", "claude.md", "topics/index.md", ".hidden/a.md", "people/.a.md"} {
		if _, _, err := f.Save(t.Context(), Note{Path: path, Title: "x", Body: "x"}, said); err == nil {
			t.Errorf("%s was written", path)
		}
	}
	if _, _, err := f.Save(t.Context(), Note{Title: "Homeless", Body: "x"}, said); err == nil {
		t.Error("a note without a place was saved")
	}
	if _, _, err := f.Save(t.Context(), Note{Type: "Commitment", Title: "Someday", Starts: "next week", Body: "x"}, said); err == nil {
		t.Error("a date that nobody can compare was saved")
	}
}

func TestAddingTheSameTwiceAndAPartOfWhatIsThere(t *testing.T) {
	f := newFolder(t)
	for _, text := range []string{"Likes tea in the morning.", "Likes tea in the morning.", "Likes tea"} {
		save(t, f, Note{Place: "me", Type: "Preference", Body: text})
	}
	if note, err := f.Read(PreferencesPath); err != nil || note.Text() != "Likes tea in the morning.\n\nLikes tea" {
		t.Errorf("%q %v", note.Text(), err)
	}
}

func TestLinksDoNotLeadOutOfTheFolder(t *testing.T) {
	f := newFolder(t)
	outside := t.TempDir()
	if err := errors.Join(os.WriteFile(filepath.Join(outside, "secret.md"), []byte("SECRET"), 0o600),
		os.Symlink(outside, filepath.Join(f.Root(), "people"))); err != nil {
		t.Fatal(err)
	}
	if note, err := f.Read("people/secret.md"); err == nil {
		t.Errorf("read %q", note.Body)
	}
	if _, _, err := f.Save(t.Context(), Note{Path: "people/new.md", Title: "New", Body: "x"}, said); err == nil {
		t.Error("written through a link")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Error("something was written outside", entries)
	}
}

func TestTwoChatsThatSaveAtOnceKeepBothNotes(t *testing.T) {
	f := newFolder(t)
	var group sync.WaitGroup
	for i := range 12 {
		group.Go(func() {
			body := fmt.Sprintf("Fact number %d.", i)
			for _, n := range []Note{
				{Place: "topics/work", Title: fmt.Sprintf("Note %d", i), Body: body},
				{Place: "topics/work", Title: "Same title", Body: body},
				{Place: "me", Type: "Preference", Body: body},
				{Path: "me/core.md", Add: body},
			} {
				if _, _, err := f.Save(t.Context(), n, said); err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Wait()
	index, core, preferences, same := contents(t, f, "index.md"), contents(t, f, "me/core.md"), contents(t, f, "me/preferences.md"), ""
	files, _ := filepath.Glob(filepath.Join(f.Root(), "topics/work/same-title*.md"))
	for _, file := range files {
		same += contents(t, f, "topics/work/"+filepath.Base(file))
	}
	for i := range 12 {
		body := fmt.Sprintf("Fact number %d.", i)
		contains(t, index, fmt.Sprintf("topics/work/note-%d.md", i))
		contains(t, core, body)
		contains(t, preferences, body)
		contains(t, same, body)
	}
}

func TestAnEditInBetweenIsNotLost(t *testing.T) {
	f := newFolder(t)
	path := save(t, f, Note{Place: "people", Title: "Anna", Body: "Sister."})
	read, err := f.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	// An editor saves after the Host has read the note and before it writes.
	f.beforeRename = func() {
		f.beforeRename = nil
		write(t, f, path, strings.Replace(contents(t, f, path), "Sister.", "Sister. Lives in Porto.", 1))
	}
	save(t, f, Note{Path: path, Add: "Likes chess."})
	contains(t, contents(t, f, path), "Lives in Porto.", "Likes chess.")
	if _, _, err := f.Save(t.Context(), Note{Path: path, Body: "Only this.", Revision: read.Revision}, said); !errors.Is(err, ErrChanged) {
		t.Errorf("an old text replaced a newer one: %v", err)
	}
	contains(t, contents(t, f, path), "Likes chess.")
}

func TestAFileEditedByHandIsNoticed(t *testing.T) {
	f := newFolder(t)
	path := save(t, f, Note{Place: "people", Title: "Anna", Body: "Sister."})
	if _, err := f.PromptSections(); err != nil {
		t.Fatal(err)
	}
	write(t, f, path, strings.ReplaceAll(contents(t, f, path), "Sister.", "Cousin."))
	write(t, f, "topics/garden/roses.md", "---\ntype: Note\ntitle: Roses\ndescription: Cut them in March.\n---\n\nCut them.\n")
	sections, err := f.PromptSections()
	if err != nil || len(sections) != 1 {
		t.Fatal(sections, err)
	}
	contains(t, sections[0].Text, "Cousin.", "topics/garden/roses.md")
	contains(t, contents(t, f, "index.md"), "Cousin.", "[Roses](topics/garden/roses.md)", "Cut them in March.")
	if err := os.Remove(filepath.Join(f.Root(), path)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.PromptSections(); err != nil {
		t.Fatal(err)
	}
	lacks(t, contents(t, f, "index.md"), path)
}

func TestABrokenNoteStillAppearsAndIsNotChangedByReading(t *testing.T) {
	f := newFolder(t)
	broken := "---\ntitle: a: b: [\n---\n\nThe plumber is Zbigniew.\n"
	write(t, f, "people/plumber.md", broken)
	write(t, f, "people/bytes.md", "\xff\xfe odd")
	write(t, f, "people/open.md", "---\ntitle: never closed\n")
	sections, err := f.PromptSections()
	if err != nil || len(sections) != 1 {
		t.Fatal(sections, err)
	}
	contains(t, sections[0].Text, "Zbigniew", "people/plumber.md")
	contains(t, contents(t, f, "index.md"), "[plumber](people/plumber.md)", "[bytes](people/bytes.md)", "[open](people/open.md)")
	if contents(t, f, "people/plumber.md") != broken || contents(t, f, "people/bytes.md") != "\xff\xfe odd" {
		t.Error("reading changed a file")
	}
	save(t, f, Note{Path: "people/plumber.md", Add: "Charges 40 euros."})
	contains(t, contents(t, f, "people/plumber.md"), "Zbigniew", "40 euros", "a: b: [")
	if note, err := f.Read("people/plumber.md"); err != nil || note.Broken {
		t.Errorf("%+v %v", note, err)
	}
}

func TestMoveFixesTheLinks(t *testing.T) {
	f := newFolder(t)
	save(t, f, Note{Path: "topics/travel/topic.md", Title: "Travel", Body: "See [the trip](../work/trip.md#when) and [Anna](../../people/anna.md)."})
	save(t, f, Note{Place: "people", Title: "Anna", Body: "Comes along on [the trip](../topics/work/trip.md)."})
	path := save(t, f, Note{Place: "topics/work", Title: "Trip", Body: "With [Anna](../../people/anna.md), [this](trip.md), [web](https://example.com/trip.md) and `[code](../../people/anna.md)`."})
	if err := f.Move(t.Context(), path, "topics/travel/2027/trip.md"); err != nil {
		t.Fatal(err)
	}
	contains(t, contents(t, f, "topics/travel/topic.md"), "(2027/trip.md#when)", "(../../people/anna.md)")
	contains(t, contents(t, f, "people/anna.md"), "(../topics/travel/2027/trip.md)")
	contains(t, contents(t, f, "topics/travel/2027/trip.md"), "[Anna](../../../people/anna.md)", "[this](trip.md)", "(https://example.com/trip.md)", "`[code](../../people/anna.md)`")
	contains(t, contents(t, f, "index.md"), "topics/travel/2027/trip.md")
	lacks(t, contents(t, f, "index.md")+contents(t, f, "log.md"), "topics/work/trip.md")
	if _, err := os.Stat(filepath.Join(f.Root(), path)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the old file is still there", err)
	}
	if err := f.Move(t.Context(), "people/anna.md", "topics/travel/topic.md"); err == nil {
		t.Error("a move replaced another note")
	}
	if err := f.Move(t.Context(), "people/nobody.md", "people/somebody.md"); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
}

func TestForgetANoteOrAPhrase(t *testing.T) {
	f := newFolder(t)
	path := save(t, f, Note{Place: "topics/home", Title: "Rua Augusta 7", Body: "The old flat."})
	save(t, f, Note{Path: "me/core.md", Add: "Lives in Porto. The old address was Rua\nAugusta 7. Speaks Dutch."})
	save(t, f, Note{Place: "people", Title: "Anna", Body: "- Sister.\n- Used to live at rua augusta 7. Then moved.\n- Plays chess.\n\nSee [the flat](../topics/home/rua-augusta-7.md)."})
	gone, err := f.Forget(t.Context(), path, nil)
	if err != nil || len(gone.Paths) == 0 || gone.Paths[0] != path {
		t.Fatal(gone, err)
	}
	contains(t, contents(t, f, "people/anna.md"), "See the flat.")
	if gone, err = f.Forget(t.Context(), "", []string{"Rua Augusta 7"}); err != nil || len(gone.Paths) != 2 {
		t.Fatal(gone, err)
	}
	core, anna := contents(t, f, "me/core.md"), contents(t, f, "people/anna.md")
	contains(t, core, "Lives in Porto. Speaks Dutch.")
	contains(t, anna, "- Sister.\n- Plays chess.")
	for _, file := range []string{core, anna, contents(t, f, "index.md"), contents(t, f, "log.md")} {
		lacks(t, strings.ToLower(file), "augusta", "address", "then moved")
	}
	if gone, err = f.Forget(t.Context(), "", []string{"not there"}); err != nil || len(gone.Paths) != 0 {
		t.Error(gone, err)
	}
	// What is always loaded is emptied and stays there.
	if _, err := f.Forget(t.Context(), "me/core.md", nil); err != nil {
		t.Fatal(err)
	}
	if note, err := f.Read("me/core.md"); err != nil || note.Text() != "" {
		t.Error(note, err)
	}
}

func TestSaveTellsOfClashes(t *testing.T) {
	f := newFolder(t)
	trip := save(t, f, Note{Type: "Commitment", Title: "Lisbon", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16", Body: "Trip."})
	for _, c := range []struct {
		title, kind, starts, state string
		clash                      bool
	}{
		{"Client", "meeting", "2027-03-15T10:00", "", true},
		{"Report", "deadline", "2027-03-16", "", true},
		{"After", "meeting", "2027-03-17", "", false},
		{"Called off", "meeting", "2027-03-14", "dropped", false},
	} {
		path, clashes, err := f.Save(t.Context(), Note{Type: "Commitment", Title: c.title, Kind: c.kind, Starts: c.starts, State: c.state, Body: "x"}, said)
		if err != nil {
			t.Fatal(err)
		}
		if found := len(clashes) == 1 && clashes[0].A == path && clashes[0].B == trip && clashes[0].Reason != ""; found != c.clash || len(clashes) > 1 {
			t.Errorf("%s: %+v", c.title, clashes)
		}
	}
}

func TestAChangeOfOneDateIsCheckedAgainstTheOther(t *testing.T) {
	f := newFolder(t)
	trip := save(t, f, Note{Type: "Commitment", Title: "Lisbon", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16", Body: "Trip."})
	client := save(t, f, Note{Type: "Commitment", Title: "Client", Kind: "meeting", Starts: "2027-04-02", Body: "x"})
	before := contents(t, f, trip)
	for _, n := range []Note{{Path: trip, Starts: "2027-04-01"}, {Path: trip, Ends: "2027-03-11"}} {
		if _, _, err := f.Save(t.Context(), n, said); err == nil || !strings.Contains(err.Error(), "before it starts on") {
			t.Errorf("%+v: %v", n, err)
		}
	}
	if after := contents(t, f, trip); after != before {
		t.Errorf("a refused change was written:\n%s", after)
	}
	for _, n := range []Note{{Path: trip, Ends: "2027-04-02"}, {Path: trip, Starts: "2027-04-01"}, {Path: trip, Starts: "2027-04-02", Ends: "2027-04-05"}} {
		if _, clashes, err := f.Save(t.Context(), n, said); err != nil || len(clashes) != 1 || clashes[0].B != client {
			t.Errorf("%+v: %+v %v", n, clashes, err)
		}
	}
}

func TestAPreferenceGivenOnlyAsADescriptionIsKept(t *testing.T) {
	for _, c := range []struct {
		note Note
		want string
	}{
		{Note{Description: "Never send fare updates."}, "Never send fare updates."},
		{Note{Title: "Fares", Description: "Never send fare updates."}, "## Fares\n\nNever send fare updates."},
		{Note{Description: "About fares.", Body: "Never send fare updates."}, "Never send fare updates."},
		{Note{Description: "About fares.", Add: "Never send fare updates."}, "Never send fare updates."},
	} {
		f := newFolder(t)
		c.note.Place, c.note.Type = "me", "Preference"
		save(t, f, c.note)
		if note, err := f.Read(PreferencesPath); err != nil || note.Text() != c.want {
			t.Errorf("%+v became %q %v", c.note, note.Text(), err)
		}
	}
}

func TestSectionsAreSplitAndNothingIsLeftOutInSilence(t *testing.T) {
	f := newFolder(t)
	save(t, f, Note{Path: "me/core.md", Body: "CORE_FACT"})
	save(t, f, Note{Place: "me", Title: "Hobbies", Body: "HOBBY_FACT"})
	save(t, f, Note{Place: "me", Type: "Preference", Body: "RULE"})
	save(t, f, Note{Place: "topics/work", Title: "Launch", Body: "LAUNCH_FACT"})
	sections, err := f.PromptSections()
	if err != nil || len(sections) != 2 || sections[0].Name != "memory:user" || sections[1].Name != "memory:notes" {
		t.Fatal(sections, err)
	}
	contains(t, sections[0].Text, "CORE_FACT", "HOBBY_FACT", "RULE", "me/core.md", "me/hobbies.md")
	contains(t, sections[1].Text, "LAUNCH_FACT", "topics/work/launch.md")
	lacks(t, sections[0].Text, "LAUNCH_FACT")
	lacks(t, sections[1].Text, "CORE_FACT", "HOBBY_FACT", "RULE")

	for i := range 40 {
		save(t, f, Note{Place: "topics/work", Title: fmt.Sprintf("Long %d", i), Description: fmt.Sprintf("Summary %d.", i), Body: strings.Repeat("Many words. ", 400)})
	}
	if sections, err = f.PromptSections(); err != nil {
		t.Fatal(err)
	}
	if len(sections[1].Text) > 2*sectionLimit {
		t.Errorf("%d bytes for the notes", len(sections[1].Text))
	}
	for i := range 40 {
		contains(t, sections[1].Text, fmt.Sprintf("topics/work/long-%d.md", i))
	}
}

func TestSettingsTexts(t *testing.T) {
	f := newFolder(t)
	save(t, f, Note{Place: "me", Type: "Preference", Body: "Short answers."})
	save(t, f, Note{Path: "me/core.md", Body: "Lives in Porto."})
	user, notes, revision, err := f.Texts()
	if err != nil || user != "Short answers." || notes != "Lives in Porto." {
		t.Fatal(user, notes, err)
	}
	text := "Long answers.\r\n\r\nNo emoji."
	if err := f.EditTexts(revision, &text, nil); err != nil {
		t.Fatal(err)
	}
	user, notes, next, _ := f.Texts()
	if user != "Long answers.\n\nNo emoji." || notes != "Lives in Porto." || next == revision {
		t.Error(user, notes)
	}
	contains(t, contents(t, f, "me/preferences.md"), "type: Preference", "by: owner", "# ")
	if err := f.EditTexts(revision, nil, &text); !errors.Is(err, ErrChanged) {
		t.Error(err)
	}
	empty := ""
	if err := f.EditTexts("", &empty, &empty); err != nil {
		t.Fatal(err)
	}
	if user, notes, _, _ = f.Texts(); user+notes != "" {
		t.Error(user, notes)
	}
}

// The same check that the owner's other folders of this format have to pass.
func TestTheFolderPassesTheFormatsCheck(t *testing.T) {
	python := ""
	for _, candidate := range [][]string{{"python3"}, {"uv", "run", "--no-project", "--with", "pyyaml", "python3"}} {
		if exec.Command(candidate[0], append(candidate[1:], "-c", "import yaml")...).Run() == nil {
			python = strings.Join(candidate, " ")
			break
		}
	}
	if python == "" {
		t.Skip("needs Python with PyYAML, or uv")
	}
	f := newFolder(t)
	save(t, f, Note{Path: "topics/travel/topic.md", Title: "Travel", Body: "Everything about trips."})
	trip := save(t, f, Note{Type: "Commitment", Title: "Trip: \"Lisbon\" [2027] & (more)", Kind: "away", Starts: "2027-03-12", Ends: "2027-03-16", Body: "Part of [Travel](../topics/travel/topic.md)."})
	save(t, f, Note{Type: "Person", Title: "Anna", Description: "Sister: likes chess - and # signs", Body: "Sister."})
	save(t, f, Note{Place: "me", Type: "Preference", Title: "No fares", Body: "Why: too many.\n\nHow to apply: everywhere."})
	save(t, f, Note{Path: "me/core.md", Add: "Lives in Porto."})
	write(t, f, "people/two words.md", "---\ntype: Person\ntitle: Two\ndescription: Words.\n---\n\nText.\n")
	if err := f.Move(t.Context(), trip, "topics/travel/lisbon.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Forget(t.Context(), "people/anna.md", nil); err != nil {
		t.Fatal(err)
	}
	save(t, f, Note{Type: "Person", Title: "Bob [the plumber]", Description: "Charges [too much]", Body: "Plumber."})
	script, err := filepath.Abs("testdata/okf-check.py")
	if err != nil {
		t.Fatal(err)
	}
	words := append(strings.Fields(python), script)
	command := exec.CommandContext(t.Context(), words[0], words[1:]...)
	command.Dir = f.Root()
	out, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(out), " 0 errors") {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Contains(string(out), "broken link") || strings.Contains(string(out), "custom key") || strings.Contains(string(out), "okf_version") {
		t.Errorf("%s", out)
	}
	t.Logf("%s", out)
}
