package memory

import (
	"cmp"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

var upkeep = Source{By: "kami/test-model", Resource: "kami-session:background#9", Title: "Background work", Upkeep: true}

func heard(session string) Source {
	return Source{By: "kami/test-model", Resource: "kami-session:" + session, Title: "Chat " + session}
}

func saveFrom(t *testing.T, f *Folder, n Note, source Source) string {
	t.Helper()
	path, _, err := f.Save(t.Context(), n, source)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func tree(t *testing.T, f *Folder) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(os.DirFS(f.Root()), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			out[name] = contents(t, f, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func due(t *testing.T, f *Folder) []string {
	t.Helper()
	changed, err := f.DueUpkeep(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func ok(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// The same work on notes that are in order, done ten times in full, changes no byte.
func TestTenUpkeepRunsWithoutNewFactsLeaveTheNotesUnchanged(t *testing.T) {
	f := newFolder(t)
	f.State = f.Root() + "-state.json"
	ok(t, f.KnowNotes())
	core, trip, topic := "Lives in Porto.\n\nPlays the cello on Mondays.", "Flights TP1022 and TP1019.", "topics/travel/topic.md"
	about, err := f.Read(CorePath)
	ok(t, err)
	_, err = f.Edit(t.Context(), CorePath, OwnerEdit{Text: core, Description: about.Description, Revision: about.Revision})
	ok(t, err)
	saveFrom(t, f, Note{Path: topic, Type: "Topic", Title: "Travel", Body: "Nothing planned."}, heard("main#1"))
	saveFrom(t, f, Note{Place: "topics/travel", Title: "Lisbon trip", Body: trip}, heard("main#2"))
	saveFrom(t, f, Note{Place: "topics/travel", Title: "Trip to Lisbon", Body: "Hotel Avenida.\n\n" + trip}, heard("work#5"))
	saveFrom(t, f, Note{Path: "cello.md", Type: "Note", Title: "Cello teacher", Body: "Marta teaches at six."}, heard("main#3"))
	if changed := due(t, f); len(changed) != 5 {
		t.Fatalf("to put in order: %q", changed)
	}

	run := func(first bool) {
		t.Helper()
		ok(t, f.StartUpkeep(due(t, f)))
		if first {
			ok(t, f.MovePart(t.Context(), upkeep, "cello.md", "me/cello-teacher.md", ""),
				f.MovePart(t.Context(), upkeep, CorePath, "me/hobbies.md", "Plays the cello on Mondays."),
				f.Merge(t.Context(), upkeep, "topics/travel/trip-to-lisbon.md", "topics/travel/lisbon-trip.md"),
				f.MovePart(t.Context(), upkeep, topic, "topics/travel/history.md", "Nothing planned."))
		}
		saveFrom(t, f, Note{Path: topic, Body: "The owner flies to Lisbon. See [the trip](lisbon-trip.md)."}, upkeep)
		ok(t, f.FinishUpkeep())
	}
	run(true)
	before := tree(t, f)
	for i := range 10 {
		if changed := due(t, f); len(changed) != 0 {
			t.Fatalf("run %d still finds %q", i, changed)
		}
		run(false)
		if after := tree(t, f); !maps.Equal(before, after) {
			t.Fatalf("run %d changed the notes:\n%v\n%v", i, before, after)
		}
	}
	// Also after a restart.
	again := NewFolder(f.Root())
	again.State = f.State
	ok(t, again.Prepare(), again.KnowNotes())
	if changed := due(t, again); len(changed) != 0 {
		t.Errorf("after a restart: %q", changed)
	}

	saved := contents(t, f, "topics/travel/lisbon-trip.md")
	contains(t, saved, "Hotel Avenida.", trip, "Trip to Lisbon", "kami-session:main#2", "kami-session:work#5")
	contains(t, contents(t, f, "me/hobbies.md"), "Plays the cello on Mondays.")
	lacks(t, contents(t, f, CorePath), "cello")
	contains(t, contents(t, f, CorePath), "Lives in Porto.")
}

func TestAMergedNoteKeepsEveryFactAndBothSources(t *testing.T) {
	f := newFolder(t)
	write(t, f, "people/anna.md", "---\ntype: Person\ntitle: Anna\ndescription: \"A friend from Porto.\"\nx-created: \"2026-03-02\"\nx-phone: \"123\"\nsources:\n- resource: kami-session:a#1\n  title: Main chat\n- resource: mail:7\n---\n\n# Anna\n\nBorn on 3 May. Likes tea.\n")
	write(t, f, "people/anna-silva.md", "---\ntype: Person\ntitle: Anna Silva\ndescription: \"Allergic to nuts.\"\nx-created: \"2026-01-05\"\nx-phone: \"456\"\nx-school: Lumiar\nsources:\n- resource: kami-session:b#4\n---\n\n# Anna Silva\n\nBorn on 3 May. Works with [Rui](rui.md).\n")
	save(t, f, Note{Place: "people", Title: "Rui", Body: "Knows [Anna](anna-silva.md)."})
	ok(t, f.Merge(t.Context(), upkeep, "people/anna-silva.md", "people/anna.md"))
	text := contents(t, f, "people/anna.md")
	contains(t, text, "Born on 3 May. Likes tea.", "Anna Silva", "Allergic to nuts.", "A friend from Porto.", "x-phone: 456", "Works with [Rui](rui.md)",
		`x-phone: "123"`, "x-school: Lumiar", "kami-session:a#1", "mail:7", "kami-session:b#4", `x-created: "2026-01-05"`)
	lacks(t, text, "background#9")
	contains(t, contents(t, f, "people/rui.md"), "[Anna](anna.md)")
	if _, err := f.Read("people/anna-silva.md"); err == nil {
		t.Error("the merged note is still there")
	}
	lacks(t, contents(t, f, "index.md"), "anna-silva")

	// What is no duplicate file, or is needed elsewhere, stays.
	save(t, f, Note{Path: "topics/travel/topic.md", Title: "Travel", Body: "Trips."})
	save(t, f, Note{Path: "topics/travel/duties/fares.md", Title: "Fares", Body: "Watch fares."})
	for _, name := range []string{CorePath, "topics/travel/topic.md", "topics/travel/duties/fares.md", "people/anna.md"} {
		if err := f.Merge(t.Context(), upkeep, name, "people/anna.md"); err == nil {
			t.Errorf("%s was merged away", name)
		}
		if _, err := f.Read(name); err != nil {
			t.Error(err)
		}
	}
}

// Words that are also a part of another sentence can say the opposite there.
func TestMergeLeavesOutOnlyWholeSentences(t *testing.T) {
	for name, from := range map[string]Note{
		"in the text":        {Body: "Born on 3 May. Allergic to nuts."},
		"in the description": {Description: "Allergic to nuts.", Body: "Born on 3 May."},
		"in the title":       {Title: "Allergic to nuts", Body: "Born on 3 May."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFolder(t)
			from.Place, from.Title = "people", cmp.Or(from.Title, "Anna Silva")
			two := save(t, f, from)
			one := save(t, f, Note{Place: "people", Title: "Anna", Body: "Born on 3 May. Not allergic to nuts."})
			ok(t, f.Merge(t.Context(), upkeep, two, one))
			contains(t, contents(t, f, one), "Not allergic to nuts.", "Allergic to nuts")
		})
	}
	// The same sentence, also in another place or wrapped, is there once.
	f := newFolder(t)
	one := save(t, f, Note{Place: "people", Title: "Anna", Body: "Born on 3 May. Allergic to nuts."})
	two := save(t, f, Note{Place: "people", Title: "Anna Silva", Body: "- Allergic to\nnuts\n- Born on **3 May**"})
	ok(t, f.Merge(t.Context(), upkeep, two, one))
	if n, err := f.Read(one); err != nil || strings.Count(strings.ToLower(n.Body), "allergic") != 1 {
		t.Errorf("the duplicate is there twice (%v):\n%s", err, n.Body)
	}
}

func TestMergeKeepsDatesThatDiffer(t *testing.T) {
	f := newFolder(t)
	one := save(t, f, Note{Type: "Commitment", Title: "Lisbon", Body: "Fly.", Starts: "2031-03-12", Ends: "2031-03-16", Kind: "away"})
	two := save(t, f, Note{Type: "Commitment", Title: "Lisbon again", Body: "Fly.", Starts: "2031-03-13", State: "waiting"})
	three := save(t, f, Note{Place: "topics/travel", Title: "Lisbon plan", Body: "Bring a hat."})
	ok(t, f.Merge(t.Context(), upkeep, two, one))
	contains(t, contents(t, f, one), "2031-03-13", "waiting", `x-starts: "2031-03-12"`)
	ok(t, f.Merge(t.Context(), upkeep, one, three))
	contains(t, contents(t, f, three), `x-starts: "2031-03-12"`, `x-ends: "2031-03-16"`, "x-kind: away", "Bring a hat.", "Fly.")
}

func TestUpkeepCannotDropAFact(t *testing.T) {
	f := newFolder(t)
	path := save(t, f, Note{Place: "people", Title: "Anna", Description: "Lives at Rua Nova 3.", Body: "Born on 3 May. Allergic to\nnuts.\n\n- Has 2 cats\n- Drives a Fiat"})
	before := contents(t, f, path)
	for _, body := range []string{"Born on 3 May. Has 2 cats. Drives a Fiat.", "Born on 13 May. Allergic to nuts. Has 2 cats. Drives a Fiat.", "Anna."} {
		_, _, err := f.Save(t.Context(), Note{Path: path, Body: body}, upkeep)
		if err == nil || !strings.Contains(err.Error(), "nothing was saved") {
			t.Fatalf("%q was accepted: %v", body, err)
		}
		if after := contents(t, f, path); after != before {
			t.Fatalf("%q changed the note:\n%s", body, after)
		}
	}
	if _, _, err := f.Save(t.Context(), Note{Path: path, Description: "A friend."}, upkeep); err == nil {
		t.Error("the address was dropped with the description")
	}
	// The same facts in another order, and one that is over, are fine.
	saveFrom(t, f, Note{Path: path, Body: "- Drives a Fiat\n- Has 2 cats\n\nBorn on **3 May**.\n\nEarlier: allergic to nuts, until 2026-12-01."}, upkeep)
	contains(t, contents(t, f, path), said.Resource)
	lacks(t, contents(t, f, path), upkeep.Resource)
	// The owner's chats correct notes as before.
	saveFrom(t, f, Note{Path: path, Body: "Born on 13 May."}, said)
	lacks(t, contents(t, f, path), "Fiat")
}

// The description that Kami makes itself joins the lines of a list, which are facts of their own.
func TestUpkeepMayReorderWhatAnAutomaticDescriptionRepeats(t *testing.T) {
	for name, each := range map[string]struct{ before, after string }{
		"a list in another order": {"- Has 2 cats\n- Drives a Fiat", "- Drives a Fiat\n- Has 2 cats"},
		"a fact that is over":     {"- Lives in Porto\n- Drives a Fiat", "- Drives a Fiat\n\nEarlier: lives in Porto, until 2026-12-01."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFolder(t)
			path := save(t, f, Note{Place: "people", Title: "Anna", Body: each.before})
			saveFrom(t, f, Note{Path: path, Body: each.after}, upkeep)
			contains(t, contents(t, f, path), each.after)
			if _, _, err := f.Save(t.Context(), Note{Path: path, Body: "- Drives a Fiat"}, upkeep); err == nil {
				t.Error("a fact was dropped")
			}
		})
	}
	t.Run("a merged note without its duplicates", func(t *testing.T) {
		f := newFolder(t)
		one := save(t, f, Note{Place: "people", Title: "Anna", Body: "- Has 2 cats\n- Drives a Fiat"})
		two := save(t, f, Note{Place: "people", Title: "Anna Silva", Body: "- Drives a Fiat\n- Born on 3 May"})
		ok(t, f.Merge(t.Context(), upkeep, two, one))
		saveFrom(t, f, Note{Path: one, Body: "- Born on 3 May\n- Drives a Fiat\n- Has 2 cats\n\nAlso called Anna Silva."}, upkeep)
		if text := contents(t, f, one); strings.Count(text, "\n- Drives a Fiat") != 1 {
			t.Errorf("the duplicate is still there:\n%s", text)
		}
	})
}

func TestATopicSummaryIsWrittenAnewButKeepsWhatOthersWrote(t *testing.T) {
	f := newFolder(t)
	topic := "topics/travel/topic.md"
	saveFrom(t, f, Note{Path: topic, Type: "Topic", Title: "Travel", Body: "Prefers trains."}, said)
	saveFrom(t, f, Note{Path: topic, Body: "Prefers trains. Flights are not booked."}, upkeep)
	saveFrom(t, f, Note{Path: topic, Add: "The passport ends in June."}, said)
	for _, body := range []string{"Flights are booked. The passport ends in June.", "Prefers trains. Flights are booked."} {
		if _, _, err := f.Save(t.Context(), Note{Path: topic, Body: body}, upkeep); err == nil {
			t.Fatalf("%q lost a fact", body)
		}
	}
	saveFrom(t, f, Note{Path: topic, Body: "Prefers trains. Flights are booked. The passport ends in June."}, upkeep)
	lacks(t, contents(t, f, topic), "not booked")
	ok(t, f.MovePart(t.Context(), upkeep, topic, "topics/travel/passport.md", "The passport ends in June."))
	saveFrom(t, f, Note{Path: topic, Body: "Prefers trains. All is ready."}, upkeep)
	contains(t, contents(t, f, "topics/travel/passport.md"), "The passport ends in June.", said.Resource)
}

func TestMovingAPartKeepsLinksListsAndSources(t *testing.T) {
	f := newFolder(t)
	save(t, f, Note{Place: "people", Title: "Marta", Body: "Teacher."})
	text := "- Lives in Porto\n- Learns the cello with [Marta](../people/marta.md)\n- Speaks Greek"
	saveFrom(t, f, Note{Path: CorePath, Body: text}, said)
	part := "- Learns the cello with [Marta](../people/marta.md)"
	ok(t, f.MovePart(t.Context(), upkeep, CorePath, "topics/music/cello.md", part))
	contains(t, contents(t, f, "topics/music/cello.md"), "[Marta](../../people/marta.md)", said.Resource)
	contains(t, contents(t, f, CorePath), "- Lives in Porto\n- Speaks Greek\n")
	if err := f.MovePart(t.Context(), upkeep, CorePath, "topics/music/cello.md", "Something else."); err == nil {
		t.Error("a text that is not there was moved")
	}
}

// The description that Kami made of a text goes with it, or it would stay for good.
func TestMovingTheWholeTextLeavesNoOldDescription(t *testing.T) {
	f := newFolder(t)
	topic := "topics/travel/topic.md"
	saveFrom(t, f, Note{Path: topic, Type: "Topic", Title: "Travel", Body: "Nothing planned."}, said)
	ok(t, f.MovePart(t.Context(), upkeep, topic, "topics/travel/history.md", "Nothing planned."))
	line := func() string {
		_, rest, _ := strings.Cut(contents(t, f, "index.md"), "- [Travel]")
		line, _, _ := strings.Cut(rest, "\n")
		return line
	}
	recalled := func() string {
		sections, err := f.PromptSections()
		ok(t, err)
		_, rest, _ := strings.Cut(sections[len(sections)-1].Text, "["+topic+"]")
		return rest
	}
	lacks(t, line()+recalled(), "Nothing planned.")
	saveFrom(t, f, Note{Path: topic, Body: "The owner flies to Lisbon."}, upkeep)
	contains(t, line(), "The owner flies to Lisbon.")
	contains(t, recalled(), "The owner flies to Lisbon.")
	n, err := f.Read(topic)
	ok(t, err)
	if n.Description != "The owner flies to Lisbon." {
		t.Errorf("the description is %q", n.Description)
	}

	// A description of its own is no copy of the text, and stays.
	garden := save(t, f, Note{Path: "topics/garden/topic.md", Type: "Topic", Title: "Garden", Description: "All about plants.", Body: "Buy seeds."})
	ok(t, f.MovePart(t.Context(), upkeep, garden, "topics/garden/seeds.md", "Buy seeds."))
	contains(t, contents(t, f, garden), "All about plants.")
}

func TestPastCommitmentsAreDoneAndNothingElse(t *testing.T) {
	f := newFolder(t)
	day := func(days int) string { return time.Now().AddDate(0, 0, days).Format(time.DateOnly) }
	paths := map[string]string{}
	for title, n := range map[string]Note{
		"over": {Starts: day(-9), Ends: day(-5), Kind: "away"}, "deadline": {Ends: day(-1), Kind: "deadline"},
		"now": {Starts: day(-3), Ends: day(0), Kind: "away"}, "open": {Starts: day(-9), Kind: "away"}, "next": {Starts: day(3)},
		"idea": {Starts: day(-9), State: "idea"}, "waiting": {Starts: day(-9), State: "waiting"}, "dropped": {Starts: day(-9), State: "dropped"}, "undated": {},
	} {
		n.Type, n.Title, n.Body = "Commitment", title, "About "+title+"."
		paths[title] = save(t, f, n)
	}
	due(t, f)
	for title, want := range map[string]string{"over": "done", "deadline": "done", "now": "active", "open": "active", "next": "active",
		"idea": "idea", "waiting": "waiting", "dropped": "dropped", "undated": "active"} {
		n, err := f.Read(paths[title])
		if err != nil || n.State != want {
			t.Errorf("%s is %s, not %s (%v)", title, n.State, want, err)
		}
		contains(t, contents(t, f, paths[title]), "About "+title+".", said.Resource)
	}
	before := tree(t, f)
	due(t, f)
	if !maps.Equal(before, tree(t, f)) {
		t.Error("the second look changed something")
	}
}

func TestUpkeepLeavesWhatOthersChangeMeanwhileForTheNext(t *testing.T) {
	f := newFolder(t)
	ok(t, f.KnowNotes())
	if changed := due(t, f); len(changed) != 0 {
		t.Fatalf("a new folder needs upkeep: %q", changed)
	}
	saveFrom(t, f, Note{Path: "topics/garden/topic.md", Type: "Topic", Title: "Garden"}, said)
	if changed := due(t, f); len(changed) != 0 {
		t.Fatalf("an empty topic needs upkeep: %q", changed)
	}
	anna, rui := save(t, f, Note{Place: "people", Title: "Anna", Body: "One."}), save(t, f, Note{Place: "people", Title: "Rui", Body: "Two."})
	ok(t, f.StartUpkeep(due(t, f)))
	saveFrom(t, f, Note{Path: anna, Add: "Three."}, upkeep)
	saveFrom(t, f, Note{Path: rui, Add: "Heard now."}, said)
	write(t, f, "people/zoe.md", "Written with an editor.")
	ok(t, f.FinishUpkeep())
	if changed := due(t, f); !slices.Equal(changed, []string{rui, "people/zoe.md"}) {
		t.Errorf("the next upkeep looks at %q", changed)
	}
	// A run that did not finish leaves everything for the next one.
	ok(t, f.StartUpkeep(due(t, f)))
	saveFrom(t, f, Note{Path: rui, Add: "Four."}, upkeep)
	if changed := due(t, f); !slices.Equal(changed, []string{rui, "people/zoe.md"}) {
		t.Errorf("after a run that failed: %q", changed)
	}
	ok(t, os.Remove(f.Root()+"/"+anna))
	if changed := due(t, f); !slices.Contains(changed, anna) {
		t.Errorf("a removed note is not noticed: %q", changed)
	}
}

func TestUpkeepLeavesWhatItWasNotToldOfForTheNext(t *testing.T) {
	f := newFolder(t)
	ok(t, f.KnowNotes())
	alpha := save(t, f, Note{Place: "people", Title: "Alpha", Body: "One."})
	gone := save(t, f, Note{Place: "people", Title: "Gone", Body: "Two."})
	ok(t, f.StartUpkeep(due(t, f)), f.FinishUpkeep())
	saveFrom(t, f, Note{Path: alpha, Add: "Three."}, said)
	told := due(t, f)
	bravo := save(t, f, Note{Place: "people", Title: "Bravo", Body: "Knows [Alpha](alpha.md)."})
	ok(t, os.Remove(f.Root()+"/"+gone))
	ok(t, f.StartUpkeep(told))
	// This corrects the link in the other note, which nobody has looked at yet.
	ok(t, f.MovePart(t.Context(), upkeep, alpha, "topics/work/alpha.md", ""), f.FinishUpkeep())
	contains(t, contents(t, f, bravo), "../topics/work/alpha.md")
	if changed := due(t, f); !slices.Equal(changed, []string{bravo, gone}) {
		t.Errorf("the next upkeep looks at %q", changed)
	}
}

func TestUpkeepDoesNotNameWhatWasForgotten(t *testing.T) {
	f := newFolder(t)
	f.State = f.Root() + "-state.json"
	save(t, f, Note{Place: "people", Title: "Zoltan", Body: "A neighbour."})
	ok(t, f.StartUpkeep(due(t, f)), f.FinishUpkeep(), f.StartUpkeep(nil))
	if _, err := f.Forget(t.Context(), "", []string{"Zoltan"}); err != nil {
		t.Fatal(err)
	}
	if changed := due(t, f); len(changed) != 0 {
		t.Errorf("the upkeep is told of %q", changed)
	}
	ok(t, f.FinishUpkeep())
	data, err := os.ReadFile(f.State)
	if err != nil {
		t.Fatal(err)
	}
	lacks(t, string(data), "zoltan")
}

// The owner's words stay the owner's after the upkeep made them part of a sentence of its own.
func TestAnOwnersFactInsideASummarySentenceIsKept(t *testing.T) {
	f := newFolder(t)
	f.State = f.Root() + "-state.json"
	topic := "topics/travel/topic.md"
	saveFrom(t, f, Note{Path: topic, Type: "Topic", Title: "Travel", Body: "Prefers trains."}, said)
	saveFrom(t, f, Note{Path: topic, Body: "Prefers trains and has no flights booked."}, upkeep)
	saveFrom(t, f, Note{Path: topic, Body: "Still prefers trains and has asked for prices."}, upkeep)
	again := NewFolder(f.Root())
	again.State = f.State
	_, _, err := again.Save(t.Context(), Note{Path: topic, Body: "All is booked."}, upkeep)
	if err == nil || !strings.Contains(err.Error(), `"prefers trains"`) || strings.Contains(err.Error(), "prices") {
		t.Fatalf("the owner's fact was dropped or is not named: %v", err)
	}
	// What the upkeep wrote around it may still be written anew.
	saveFrom(t, again, Note{Path: topic, Body: "Prefers trains. All is booked."}, upkeep)
	saveFrom(t, again, Note{Path: topic, Body: "Prefers trains. Is back home."}, upkeep)
	if _, _, err := again.Save(t.Context(), Note{Path: topic, Body: "Is back home."}, upkeep); err == nil {
		t.Fatal("the owner's fact was dropped")
	}
	// The owner can still take it back.
	saveFrom(t, again, Note{Path: topic, Body: "Is back home."}, said)
	saveFrom(t, again, Note{Path: topic, Body: "Is back home. Nothing is open."}, upkeep)
	data, err := os.ReadFile(f.State)
	ok(t, err)
	lacks(t, string(data), "trains")
}

func TestACommitmentMergedIntoAnotherNoteStillClashes(t *testing.T) {
	for name, plan := range map[string]Note{
		"a note without dates": {},
		"a note with its own":  {Starts: "2031-04-02", Ends: "2031-04-03", State: "done", Kind: "event"},
		"an idea":              {Type: "Commitment", Starts: "2031-04-02", Ends: "2031-04-03", State: "idea", Kind: "event"},
		"what is done":         {Type: "Commitment", Starts: "2031-04-02", Ends: "2031-04-03", State: "done", Kind: "event"},
		"what was dropped":     {Type: "Commitment", Starts: "2031-04-02", Ends: "2031-04-03", State: "dropped", Kind: "event"},
		"an idea without days": {Type: "Commitment", State: "idea"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFolder(t)
			trip := save(t, f, Note{Type: "Commitment", Title: "Lisbon", Body: "Fly.", Starts: "2031-03-12", Ends: "2031-03-16", Kind: "away"})
			plan.Place, plan.Title, plan.Body = "topics/travel", "Lisbon plan", "Bring a hat."
			into := save(t, f, plan)
			ok(t, f.Merge(t.Context(), upkeep, trip, into))
			_, clashes, err := f.Save(t.Context(), Note{Type: "Commitment", Title: "Dentist", Body: "Check.", Starts: "2031-03-13T10:00"}, said)
			ok(t, err)
			if len(clashes) != 1 || clashes[0].B != into {
				t.Errorf("clashes: %+v\n%s", clashes, contents(t, f, into))
			}
			merged, err := f.Read(into)
			ok(t, err)
			if merged.Starts != "2031-03-12" || merged.Ends != "2031-03-16" || merged.Kind != "away" || !merged.binding() {
				t.Errorf("what holds is not that of the trip:\n%s", contents(t, f, into))
			}
			contains(t, merged.Body, "Bring a hat.", "Fly.", plan.Starts, plan.Ends, plan.State, plan.Kind)
		})
	}
	// A person does not become a commitment, so what still holds stays a note of its own.
	f := newFolder(t)
	trip := save(t, f, Note{Type: "Commitment", Title: "Lisbon", Body: "Fly.", Starts: "2031-03-12"})
	anna := save(t, f, Note{Place: "people", Title: "Anna", Body: "A friend."})
	if err := f.Merge(t.Context(), upkeep, trip, anna); err == nil {
		t.Error("the commitment is gone")
	}
	contains(t, contents(t, f, trip), "Fly.")
	lacks(t, contents(t, f, anna), "Fly.")
}

func TestWhatOthersWroteIsStillPendingAfterItWasMovedOrMerged(t *testing.T) {
	for name, act := range map[string]func(f *Folder, from string) (string, error){
		"moved": func(f *Folder, from string) (string, error) {
			to := "topics/work/anna.md"
			return to, f.MovePart(t.Context(), upkeep, from, to, "")
		},
		"moved twice": func(f *Folder, from string) (string, error) {
			to := "topics/work/anna.md"
			if err := f.MovePart(t.Context(), upkeep, from, "me/anna.md", ""); err != nil {
				return to, err
			}
			return to, f.MovePart(t.Context(), upkeep, "me/anna.md", to, "")
		},
		"a part moved": func(f *Folder, from string) (string, error) {
			to := "topics/work/anna.md"
			return to, f.MovePart(t.Context(), upkeep, from, to, "Heard now.")
		},
		"merged": func(f *Folder, from string) (string, error) {
			return "people/anna-silva.md", f.Merge(t.Context(), upkeep, from, "people/anna-silva.md")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFolder(t)
			ok(t, f.KnowNotes())
			from := save(t, f, Note{Place: "people", Title: "Anna", Body: "One."})
			save(t, f, Note{Place: "people", Title: "Anna Silva", Body: "Two."})
			linked := save(t, f, Note{Place: "people", Title: "Rui", Body: "Knows [Anna](anna.md)."})
			ok(t, f.StartUpkeep(due(t, f)))
			saveFrom(t, f, Note{Path: from, Add: "Heard now."}, said)
			to, err := act(f, from)
			ok(t, err, f.FinishUpkeep())
			changed := due(t, f)
			if !slices.Contains(changed, to) || slices.Contains(changed, linked) {
				t.Errorf("the next upkeep looks at %q", changed)
			}
		})
	}
}
