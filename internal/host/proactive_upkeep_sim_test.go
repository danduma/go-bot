//go:build sim

package host

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"kami/harness/agent"
	"kami/harness/clock"
	"kami/harness/memory"
	"kami/internal/hostruntime"
	"kami/internal/modelsettings"
)

// A real Host's background Agent puts notes in order in the night after they changed, with
// the real memory tool, and then not for ten nights without a change.
func TestTheNightlyUpkeepPutsChangedNotesInOrderOnce(t *testing.T) {
	start := time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)
	t.Setenv("TZ", "UTC")
	t.Cleanup(clock.Start(start))
	root, main := t.TempDir(), uuid.NewString()
	folder := memory.NewFolder(filepath.Join(root, "memory"))
	folder.State = filepath.Join(root, "clashes.json")
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := folder.KnowNotes(); err != nil {
		t.Fatal(err)
	}
	step, refused := 0, ""
	model := scriptedModel(t, func(_ int, body string) []any {
		if !strings.Contains(body, "Put the memory in order.") || !strings.Contains(body, `"background_progress"`) {
			return backgroundText("Noted.")
		}
		step++
		switch step {
		case 1:
			return backgroundCall("memory", map[string]any{"action": "merge", "path": "people/anna-silva.md", "to": "people/anna.md"})
		case 2:
			return backgroundCall("memory", map[string]any{"action": "save", "path": "people/anna.md", "body": "A friend."})
		case 3:
			refused = body
			return backgroundCall("memory", map[string]any{"action": "save", "path": "topics/travel/topic.md", "body": "Anna comes along to Lisbon."})
		}
		return backgroundText("In order.")
	})
	f := newBackgroundFixture(t, root, main, model)
	f.b.memory = folder
	build := f.b.build
	f.b.build = func(id, cwd, preset string) (*hostruntime.NativeRuntime, error) {
		runtime, err := build(id, cwd, preset)
		if err == nil {
			runtime.Factory.Memory = folder
		}
		return runtime, err
	}
	save := func(n memory.Note, chat string) string {
		t.Helper()
		path, _, err := folder.Save(t.Context(), n, memory.Source{By: "kami/test", Resource: "kami-session:" + chat})
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	save(memory.Note{Place: "people", Title: "Anna", Body: "Born on 3 May."}, "one")
	save(memory.Note{Place: "people", Title: "Anna Silva", Body: "Allergic to nuts."}, "two")
	save(memory.Note{Path: "topics/travel/topic.md", Type: "Topic", Title: "Travel"}, "three")
	trip := save(memory.Note{Type: "Commitment", Title: "Dinner", Body: "With Anna.", Starts: "2031-03-04"}, "four")
	if err := f.b.service.Configure(true, main); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(f.ctx, 60*time.Second)
	defer cancel()
	jump := func(days int) {
		t.Helper()
		if err := clock.Advance(ctx, clock.Now().Add(time.Duration(days)*24*time.Hour), nil); err != nil {
			t.Fatal(err)
		}
		if state := f.b.service.Snapshot(); state.LastError != "" {
			t.Fatal(state.LastError)
		}
	}
	jump(1)
	if step != 4 {
		t.Fatalf("the model took %d steps", step)
	}
	if !strings.Contains(refused, "nothing was saved") {
		t.Error("the model was not told what it would lose")
	}
	anna, err := folder.Read("people/anna.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Born on 3 May.", "Allergic to nuts.", "kami-session:one", "kami-session:two"} {
		if !strings.Contains(string(anna.Bytes()), want) {
			t.Errorf("%q is missing in\n%s", want, anna.Bytes())
		}
	}
	if topic, err := folder.Read("topics/travel/topic.md"); err != nil || topic.Text() != "Anna comes along to Lisbon." {
		t.Errorf("topic: %q %v", topic.Text(), err)
	}
	if n, err := folder.Read(trip); err != nil || n.State != "done" {
		t.Errorf("the dinner is %q %v", n.State, err)
	}

	turns := f.b.service.Snapshot().CompletedTurn
	revisions := func() string {
		notes, err := folder.Notes()
		if err != nil {
			t.Fatal(err)
		}
		all := map[string]string{}
		for _, n := range notes {
			all[n.Path] = n.Revision
		}
		data, _ := json.Marshal(all)
		return string(data)
	}
	before := revisions()
	for range 10 {
		jump(1)
	}
	if now := f.b.service.Snapshot().CompletedTurn; step != 4 || now != turns {
		t.Errorf("ten quiet nights took %d model steps and %d turns", step-4, now-turns)
	}
	if after := revisions(); after != before {
		t.Errorf("the notes changed\n%s\n%s", before, after)
	}
}

// What the upkeep is told of and what it takes as done are the same notes, also if others
// change while the run is prepared, or before an interrupted run is made up for.
func TestANoteChangedWhileTheUpkeepIsPreparedIsNotSkipped(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		t.Run(map[bool]string{false: "at once", true: "after an interruption"}[interrupted], func(t *testing.T) {
			t.Setenv("TZ", "UTC")
			t.Cleanup(clock.Start(time.Date(2031, 3, 4, 8, 0, 0, 0, time.UTC)))
			root, main := t.TempDir(), uuid.NewString()
			folder := memory.NewFolder(filepath.Join(root, "memory"))
			folder.State = filepath.Join(root, "clashes.json")
			if err := errors.Join(folder.Prepare(), folder.KnowNotes()); err != nil {
				t.Fatal(err)
			}
			save := func(title, body string) {
				if _, _, err := folder.Save(context.Background(), memory.Note{Place: "people", Title: title, Body: body}, memory.Source{By: "kami/test"}); err != nil {
					t.Error(err)
				}
			}
			var bodies []string
			model := scriptedModel(t, func(_ int, body string) []any {
				bodies = append(bodies, body)
				return backgroundText("In order.")
			})
			f := newBackgroundFixture(t, root, main, model)
			f.b.memory = folder
			prepared := 0
			var working modelsettings.Snapshot
			setModels := func(snapshot modelsettings.Snapshot) modelsettings.Snapshot {
				f.models.mu.Lock()
				defer f.models.mu.Unlock()
				old := f.models.snapshot
				f.models.snapshot = snapshot
				return old
			}
			f.b.capabilityContext = func() ([]agent.RuntimeContextSection, error) {
				if len(f.b.upkeep) > 0 {
					if prepared++; prepared == 1 {
						if interrupted { // The message is accepted, and then there is no model.
							working = setModels(modelsettings.Snapshot{})
						} else {
							save("Bravo", "Likes tea.")
						}
					}
				}
				return nil, nil
			}
			save("Alpha", "Likes coffee.")
			if err := f.b.service.Configure(true, main); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(f.ctx, 60*time.Second)
			defer cancel()
			night := func(hours int) {
				t.Helper()
				if err := clock.Advance(ctx, clock.Now().Add(time.Duration(hours)*time.Hour), nil); err != nil {
					t.Fatal(err)
				}
			}
			night(1)
			if interrupted {
				night(20)
				if prepared != 1 || f.b.service.Snapshot().LastError == "" {
					t.Fatalf("the first upkeep was not interrupted: %d", prepared)
				}
				save("Bravo", "Likes tea.")
				setModels(working)
			}
			for range 3 {
				night(24)
			}
			if state := f.b.service.Snapshot(); state.LastError != "" {
				t.Fatal(state.LastError)
			}
			all := strings.Join(bodies, "\n")
			for _, name := range []string{"people/alpha.md", "people/bravo.md"} {
				if !strings.Contains(all, `[\"`+name) && !strings.Contains(all, `,\"`+name) {
					t.Errorf("no upkeep was told of %s", name)
				}
			}
			if changed, err := folder.DueUpkeep(t.Context()); err != nil || len(changed) != 0 {
				t.Errorf("still to put in order: %q %v", changed, err)
			}
		})
	}
}
