package memory

import (
	"errors"
	"os"
	"strings"
	"testing"
)

const topicNote = "---\ntype: Topic\ntitle: Home\ndescription: The move to Rua Augusta 7.\nx-session: 11111111-2222-3333-4444-555555555555\nx-map: near Rua Augusta 7\n---\n\n# Home\n\nThe move is in May. Boxes go to Rua Augusta 7 first. The van is booked.\n"

func forgetFixture(t *testing.T) *Folder {
	t.Helper()
	f := newFolder(t)
	save(t, f, Note{Place: "topics/home", Title: "Rua Augusta 7", Body: "The old flat."})
	save(t, f, Note{Path: "me/core.md", Add: "Lives in Porto.\nEarlier: Av. nova, Rua Augusta 7, 3rd fl. on the left, until 2026-12-24.\nSpeaks Dutch."})
	write(t, f, "topics/home/topic.md", topicNote)
	return f
}

func TestForgetPreviewShowsExactlyWhatGoesAndChangesNothing(t *testing.T) {
	f := forgetFixture(t)
	files := []string{"me/core.md", "topics/home/topic.md", "topics/home/rua-augusta-7.md", "index.md", "log.md"}
	if _, err := f.Notes(); err != nil { // Brings the index up to date with the written topic.
		t.Fatal(err)
	}
	before := map[string]string{}
	for _, file := range files {
		before[file] = contents(t, f, file)
	}
	plan, err := f.PreviewForget("", []string{"Rua Augusta 7"})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if contents(t, f, file) != before[file] {
			t.Errorf("the preview changed %s", file)
		}
	}
	byPath := map[string]NoteCut{}
	for _, cut := range plan {
		byPath[cut.Path] = cut
	}
	if len(plan) != 3 || !byPath["topics/home/rua-augusta-7.md"].Whole || byPath["topics/home/topic.md"].Whole {
		t.Fatalf("%+v", plan)
	}
	contains(t, strings.Join(byPath["me/core.md"].Texts, "\n"), "Earlier: Av. nova, Rua Augusta 7, 3rd fl. on the left, until 2026-12-24.")
	contains(t, strings.Join(byPath["topics/home/topic.md"].Texts, "\n"), "Boxes go to Rua Augusta 7 first.", "near Rua Augusta 7", "The move to Rua Augusta 7.")

	gone, err := f.ForgetApproved(t.Context(), "", []string{"Rua Augusta 7"}, plan)
	if err != nil || len(gone.Paths) != 3 {
		t.Fatal(gone, err)
	}
	contains(t, contents(t, f, "me/core.md"), "Lives in Porto.\nSpeaks Dutch.")
	topic := contents(t, f, "topics/home/topic.md")
	contains(t, topic, "x-session: 11111111-2222-3333-4444-555555555555", "The move is in May. The van is booked.")
	for _, file := range []string{"me/core.md", "topics/home/topic.md", "index.md", "log.md"} {
		lacks(t, strings.ToLower(contents(t, f, file)), "augusta", "3rd fl", "av. nova")
	}
}

func TestForgetAppliesOnlyWhatWasApproved(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Folder){
		"another note got the fact": func(t *testing.T, f *Folder) {
			save(t, f, Note{Place: "people", Title: "Anna", Body: "She has the keys of Rua Augusta 7."})
		},
		"a note that goes as a whole says more": func(t *testing.T, f *Folder) {
			save(t, f, Note{Path: "topics/home/rua-augusta-7.md", Add: "The deposit was never paid back."})
		},
		"a sentence says something else": func(t *testing.T, f *Folder) {
			write(t, f, "topics/home/topic.md", strings.Replace(topicNote, "first.", "first, with the piano.", 1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := forgetFixture(t)
			phrases := []string{"Rua Augusta 7"}
			plan, err := f.PreviewForget("", phrases)
			if err != nil {
				t.Fatal(err)
			}
			change(t, f)
			gone, err := f.ForgetApproved(t.Context(), "", phrases, plan)
			if !errors.Is(err, ErrChanged) || len(gone.Paths) != 0 {
				t.Fatal(gone, err)
			}
			contains(t, contents(t, f, "me/core.md"), "Rua Augusta 7")
			contains(t, contents(t, f, "topics/home/rua-augusta-7.md"), "The old flat.")
		})
	}

	// What does not matter to the card, or is gone already, is no reason to ask again.
	f := forgetFixture(t)
	phrases := []string{"Rua Augusta 7"}
	plan, err := f.PreviewForget("", phrases)
	if err != nil {
		t.Fatal(err)
	}
	save(t, f, Note{Path: "me/core.md", Add: "Likes chess."})
	if err := os.Remove(f.Root() + "/topics/home/rua-augusta-7.md"); err != nil {
		t.Fatal(err)
	}
	if gone, err := f.ForgetApproved(t.Context(), "", phrases, plan); err != nil || len(gone.Paths) != 2 {
		t.Fatal(gone, err)
	}
	contains(t, contents(t, f, "me/core.md"), "Likes chess.")
}

// The description of a short note is its whole text, so it changes with either fact.
func TestForgetTwoApprovedFactsOfOneNote(t *testing.T) {
	f := newFolder(t)
	path := save(t, f, Note{Place: "people", Title: "Anna", Body: "Her cat is Miso. She plays chess. She lived at Rua Augusta 7."})
	facts := [][]string{{"Miso"}, {"Rua Augusta 7"}}
	var plans [][]NoteCut
	for _, phrases := range facts {
		plan, err := f.PreviewForget(path, phrases)
		if err != nil || len(plan) != 1 || len(plan[0].Texts) != 1 {
			t.Fatal(plan, err)
		}
		plans = append(plans, plan)
	}
	for i, phrases := range facts {
		if gone, err := f.ForgetApproved(t.Context(), path, phrases, plans[i]); err != nil || len(gone.Paths) != 1 {
			t.Fatal(phrases, gone, err)
		}
	}
	note := contents(t, f, path)
	contains(t, note, "She plays chess.")
	lacks(t, note, "Miso", "Augusta")
}

// A title that is gone can still be in the log.
func TestForgetCleansTheLogWithoutANote(t *testing.T) {
	f := newFolder(t)
	path := save(t, f, Note{Place: "people", Title: "Rua Augusta 7", Body: "x"})
	save(t, f, Note{Path: path, Title: "Flat"})
	if err := os.Remove(f.Root() + "/" + path); err != nil {
		t.Fatal(err)
	}
	contains(t, contents(t, f, "log.md"), "Rua Augusta 7")
	if _, err := f.ForgetApproved(t.Context(), "", []string{"Rua Augusta 7"}, nil); err != nil {
		t.Fatal(err)
	}
	lacks(t, contents(t, f, "log.md"), "Rua Augusta 7")
}

func TestForgetTopicTitleKeepsTheTopic(t *testing.T) {
	f := newFolder(t)
	write(t, f, "topics/porto/topic.md", "---\ntype: Topic\ntitle: Porto\nx-session: 11111111-2222-3333-4444-555555555555\n---\n\n# Porto\n\nPorto is where the flat is. Rent is due on Monday.\n")
	if _, err := f.Forget(t.Context(), "", []string{"Porto"}); err != nil {
		t.Fatal(err)
	}
	topic := contents(t, f, "topics/porto/topic.md")
	contains(t, topic, "x-session:", "title: Porto", "Rent is due on Monday.")
	lacks(t, topic, "where the flat is")
}

// The path of a note is made of its title, and models see it in the answers of tools.
func TestPhrasesFindPathsAndFacts(t *testing.T) {
	phrases, err := NewPhrases([]string{"Rua  Augusta 7"})
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]bool{"topics/home/rua-augusta-7.md": true, "RUA\nAugusta 7": true, "Rua Augusta 8": false, "Augusta": false} {
		if phrases.In(text) != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
	if _, err := NewPhrases([]string{" ", ""}); err == nil {
		t.Error("no phrase was taken for one")
	}
	got := Facts("# Anna\n\n- She lives in Porto. Ok.\n\n彼女はリスボンの港の近くに住んでいます。はい。")
	if want := []string{"She lives in Porto.", "彼女はリスボンの港の近くに住んでいます。"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q", got)
	}
}
