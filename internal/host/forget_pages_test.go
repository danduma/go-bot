package host

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"kami/harness/agent"
	"kami/harness/memory"
	"kami/harness/recall"
	"kami/internal/approvals"
	"kami/internal/board"
	"kami/internal/proactive"
)

// modelReads is everything that the model gets from the pages and the plans, by place.
func (f *forgetFixture) modelReads() map[string]string {
	f.t.Helper()
	encode := func(value any) string { raw, _ := json.Marshal(value); return string(raw) }
	out := map[string]string{
		"recall":     encode(recallPlace(f.folder, f.chat, false, f.pages, recall.Turn{}).Goals),
		"background": f.pages.BackgroundSection().Text,
		"sections":   encode(f.pages.Sections()),
		"plans":      encode(f.background.service.Snapshot()),
	}
	for _, tool := range f.pages.Tools() {
		text, err := tool.Execute(f.t.Context(), json.RawMessage(`{"operation":"list"}`))
		if err != nil {
			f.t.Fatal(err)
		}
		out[tool.Spec().Name] = text
	}
	return out
}

func (f *forgetFixture) goal(title, detail string) board.Goal {
	f.t.Helper()
	goal, err := f.pages.CreateGoal(board.GoalChange{Title: &title, Detail: &detail})
	if err != nil {
		f.t.Fatal(err)
	}
	return goal
}

func (f *forgetFixture) plan(id, purpose string) {
	f.t.Helper()
	if _, err := f.background.service.ManageProgress("create", id, time.Now().Add(24*time.Hour).Format(time.RFC3339), purpose); err != nil {
		f.t.Fatal(err)
	}
}

func TestForgettingReachesThePagesAndPlans(t *testing.T) {
	f := newForgetFixture(t)
	f.goal("Return the keys of "+oldAddress, "Ask the landlord.")
	f.goal("Learn Portuguese", "Reach B1. The class was next to "+oldAddress+".")
	if err := f.pages.SetIdeas([]board.Idea{
		{Title: "Compare gyms", Detail: "Three near you.", Category: "Health", Prompt: "Compare gyms"},
		{Title: "Get the deposit back", Detail: "A letter.", Category: "Home", Prompt: "Write to the landlord of " + oldAddress},
	}); err != nil {
		t.Fatal(err)
	}
	for _, post := range []board.Post{{Title: "Harbour news", Body: "The bridge is open. It is far from " + oldAddress + "."}, {Title: "Rain", Body: "Take a coat."}} {
		if _, err := f.pages.AddPost(post); err != nil {
			t.Fatal(err)
		}
	}
	brief, personality := "News on Porto. Nothing about "+oldAddress+".", "Be brief. Never mention "+oldAddress+"."
	if err := f.pages.Configure(board.Settings{FeedBrief: &brief, Personality: &personality}); err != nil {
		t.Fatal(err)
	}
	f.plan("keys", "Check who has the keys of "+oldAddress)
	f.plan("plants", "Remind the owner of the plants")
	for place, text := range f.modelReads() {
		if !strings.Contains(text, oldAddress) {
			t.Fatalf("%s does not have the fact to begin with: %s", place, text)
		}
	}

	// Nothing but the pages and plans has it, which is enough for a card.
	f.tasks.texts = nil
	ask := func() approvals.Request {
		t.Helper()
		if _, err := f.forget.ask(t.Context(), approvals.Origin{Chat: f.chat}, "", []string{oldAddress}); err != nil {
			t.Fatal(err)
		}
		waiting := f.waiting()
		if len(waiting) != 1 {
			t.Fatalf("%+v", waiting)
		}
		return waiting[0]
	}
	card := ask()
	for _, want := range []string{"Goal: Return the keys of " + oldAddress + " (all of it)", "- Ask the landlord.", "Goal: Learn Portuguese\n- The class was next to", "Idea: Get the deposit back (all of it)",
		"Post: Harbour news\n- It is far from", "- Nothing about", "- Never mention", "- Check who has the keys"} {
		if !strings.Contains(card.Detail, want) {
			t.Errorf("the card does not show %q:\n%s", want, card.Detail)
		}
	}
	for _, other := range []string{"Reach B1", "Compare gyms", "The bridge is open", "plants"} {
		if strings.Contains(card.Detail, other) {
			t.Errorf("the card shows %q, which stays", other)
		}
	}
	if r := f.answer(card, false); r.State != approvals.Refused || !strings.Contains(f.modelReads()["goals"], oldAddress) {
		t.Fatalf("a refusal removed something: %+v", r)
	}

	r := f.answer(ask(), true)
	if r.State != approvals.Done || strings.Contains(r.Outcome, oldAddress) {
		t.Fatalf("%+v", r)
	}
	reads := f.modelReads()
	for place, text := range reads {
		if strings.Contains(text, "Augusta") {
			t.Errorf("%s still has it: %s", place, text)
		}
	}
	for place, kept := range map[string][]string{
		"recall": {"Learn Portuguese", "Reach B1."}, "ideas": {"Compare gyms"}, "feed": {"The bridge is open.", "Take a coat.", "News on Porto."},
		"sections": {"Be brief."}, "plans": {"Remind the owner of the plants"},
	} {
		for _, want := range kept {
			if !strings.Contains(reads[place], want) {
				t.Errorf("%s lost %q: %s", place, want, reads[place])
			}
		}
	}
	if saved := f.file("board.json"); strings.Contains(saved, "Augusta") {
		t.Error("the saved pages still have it")
	}
}

func TestForgettingAsksAgainWhenAPageSaysMore(t *testing.T) {
	f := newForgetFixture(t)
	f.note(memory.Note{Path: memory.CorePath, Add: "The old address was " + oldAddress + "."})
	f.say(f.chat, "Forget the old address.")
	first := f.waiting()[0]
	f.goal("Learn Portuguese", "Meet at "+oldAddress+".")
	if r := f.answer(first, true); r.State != approvals.Failed || strings.Contains(r.Outcome, oldAddress) || !strings.Contains(f.file("memory/me/core.md"), oldAddress) {
		t.Fatalf("%+v", r)
	}
	again := f.waiting()
	if len(again) != 1 || !strings.Contains(again[0].Detail, "Meet at "+oldAddress) {
		t.Fatalf("%+v", again)
	}
	if r := f.answer(again[0], true); r.State != approvals.Done || strings.Contains(f.modelReads()["goals"], oldAddress) || strings.Contains(f.file("memory/me/core.md"), oldAddress) {
		t.Fatalf("%+v", r)
	}
}

func TestForgettingTwoFactsOfOneNoteAsksTwice(t *testing.T) {
	f := newForgetFixture(t)
	path := f.note(memory.Note{Place: "people", Title: "Anna", Body: "Her cat is Miso. She plays chess. Her old address was " + oldAddress + "."})
	other := f.note(memory.Note{Place: "people", Title: "Bo", Body: "He feeds Miso on Sundays. He swims."})
	ask := func(path string, phrases ...string) {
		t.Helper()
		if _, err := f.forget.ask(t.Context(), approvals.Origin{Chat: f.chat}, path, phrases); err != nil {
			t.Fatal(err)
		}
	}
	ask(path, "Miso")
	ask(path, oldAddress)
	ask(other, "Miso") // The same words, but other text would go.
	waiting := f.waiting()
	if len(waiting) != 3 {
		t.Fatalf("a request took the place of another: %+v", waiting)
	}
	ask(path, "cat is Miso") // This one is a correction.
	if now := f.waiting(); len(now) != 3 {
		t.Fatalf("a correction got its own card: %+v", now)
	}
	for _, r := range f.waiting() {
		if done := f.answer(r, true); done.State != approvals.Done {
			t.Fatalf("%+v", done)
		}
	}
	if text := f.file("memory/people/anna.md"); strings.Contains(text, "Miso") || strings.Contains(text, oldAddress) || !strings.Contains(text, "She plays chess.") {
		t.Error(text)
	}
	if text := f.file("memory/people/bo.md"); strings.Contains(text, "Miso") || !strings.Contains(text, "He swims.") {
		t.Error(text)
	}
}

func TestForgetScopesAboutTheSameFact(t *testing.T) {
	for name, c := range map[string]struct {
		a, b forgetScope
		want bool
	}{
		"longer phrase":            {forgetScope{Phrases: []string{"Miso"}}, forgetScope{Phrases: []string{"the cat miso"}}, true},
		"fewer phrases":            {forgetScope{Phrases: []string{"Miso", "chess"}}, forgetScope{Phrases: []string{"Miso"}}, true},
		"each has one of its own":  {forgetScope{Phrases: []string{"Miso", "chess"}}, forgetScope{Phrases: []string{"Miso", "swims"}}, false},
		"one note, two facts":      {forgetScope{Path: "a.md", Phrases: []string{"Miso"}}, forgetScope{Path: "a.md", Phrases: []string{"chess"}}, false},
		"one fact, two notes":      {forgetScope{Path: "a.md", Phrases: []string{"Miso"}}, forgetScope{Path: "b.md", Phrases: []string{"Miso"}}, false},
		"one note, then all notes": {forgetScope{Path: "a.md", Phrases: []string{"Miso"}}, forgetScope{Phrases: []string{"Miso"}}, true},
		"the same whole note":      {forgetScope{Path: "a.md"}, forgetScope{Path: "a.md"}, true},
		"a fact and a whole note":  {forgetScope{Path: "a.md", Phrases: []string{"Miso"}}, forgetScope{Path: "a.md"}, false},
	} {
		if c.a.about(c.b) != c.want || c.b.about(c.a) != c.want {
			t.Errorf("%s: want %v", name, c.want)
		}
	}
}

// A run reads the context that was collected at its start again at every step.
func TestForgettingReachesARunThatIsGoingOn(t *testing.T) {
	f := newForgetFixture(t)
	f.goal("Learn Portuguese", "Meet at "+oldAddress+". Reach B1.")
	collected := []agent.RuntimeContextSection{f.pages.BackgroundSection()}
	if text := f.background.cuts.apply(collected)[0].Text; !strings.Contains(text, oldAddress) {
		t.Fatal(text)
	}
	if _, err := f.forget.ask(t.Context(), approvals.Origin{Chat: f.chat}, "", []string{oldAddress}); err != nil {
		t.Fatal(err)
	}
	if r := f.answer(f.waiting()[0], true); r.State != approvals.Done {
		t.Fatalf("%+v", r)
	}
	if text := f.background.cuts.apply(collected)[0].Text; strings.Contains(text, oldAddress) || !strings.Contains(text, "Reach B1.") {
		t.Error(text)
	}
	// The next run collects again, and the owner may have said it anew.
	_ = f.background.prepareAgent(t.Context(), proactive.State{SessionID: f.background.service.Snapshot().SessionID})
	if text := f.background.cuts.apply(collected)[0].Text; !strings.Contains(text, oldAddress) {
		t.Error("a later run is still cut")
	}
}
