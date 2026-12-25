package apps

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func recordChanges(s *Store) func() []string {
	var changes []string
	s.OnChange(func(change Change) {
		raw, _ := json.Marshal(change)
		changes = append(changes, string(raw))
	})
	return func() []string {
		s.changeMu.Lock()
		defer s.changeMu.Unlock()
		seen := changes
		changes = nil
		return seen
	}
}

func TestEverySavedChangeIsAnnouncedOnce(t *testing.T) {
	s, _ := testStore(t)
	changes := recordChanges(s)
	expect := func(what string, want ...string) {
		t.Helper()
		if got := changes(); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("%s announced %q, want %q", what, got, want)
		}
	}
	v := newTestApp(t, s)
	id := `{"app":"` + v.ID + `"`
	expect("creating", id+`,"position":0}`)
	if _, err := writeTestRecord(s, t.Context(), v.ID, recordSnapshot{Value: json.RawMessage(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}
	expect("saving in a draft", id+`,"position":1}`)
	first := publishTree(t, s, v.ID, map[string]string{"index.html": "one"})
	expect("the first build", id+`,"build":"`+first.Build+`","position":1}`)
	if _, err := writeTestRecord(s, t.Context(), v.ID, recordSnapshot{Value: json.RawMessage(`{"n":2}`), Revision: 1}); err != nil {
		t.Fatal(err)
	}
	expect("saving", id+`,"build":"`+first.Build+`","position":2}`)
	if _, err := s.WriteRecords(t.Context(), v.ID, []RecordMutation{recordEdit("bad", "patch", "notes", "missing", `{}`)}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	expect("a refused save")
	first.Pinned = false
	if _, err := s.Update(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	expect("unpinning", id+`,"build":"`+first.Build+`","position":2}`)
	if _, err := s.PublishFiles(t.Context(), v.ID, t.TempDir(), "."); err == nil {
		t.Fatal("published an empty folder")
	}
	expect("a failed build")
	for range 2 {
		if err := s.Delete(t.Context(), v.ID); err != nil {
			t.Fatal(err)
		}
	}
	expect("deleting twice", id+`,"deleted":true}`)
}

func TestMarketChangesAreAnnounced(t *testing.T) {
	s, _ := testStore(t)
	changes := recordChanges(s)
	folder := writeTree(t, t.TempDir(), map[string]string{
		"project/main.js": "one", "app/index.html": "<h1>one</h1>",
		"next/project/main.js": "two", "next/app/index.html": "<h1>two</h1>",
	})
	v, err := s.Import(t.Context(), "Trip", "other", filepath.Join(folder, "project"), filepath.Join(folder, "app"), nil)
	if err != nil {
		t.Fatal(err)
	}
	event := func(build string) string {
		return `{"app":"` + v.ID + `","build":"` + build + `","position":0}`
	}
	if got := changes(); len(got) != 1 || got[0] != event(v.Build) {
		t.Fatalf("installing: %q", got)
	}
	update := func(record func(App) error) (App, error) {
		return s.Replace(t.Context(), v.ID, filepath.Join(folder, "next", "project"), filepath.Join(folder, "next", "app"), record)
	}
	lost := errors.New("not recorded")
	var shown string
	if _, err = update(func(next App) error { shown = next.Build; return lost }); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	// The unrecorded build was live for a moment, so clients must hear about both changes.
	if got := changes(); len(got) != 2 || got[0] != event(shown) || got[1] != event(v.Build) {
		t.Fatalf("failed update: %q", got)
	}
	if now, err := s.Get(t.Context(), v.ID); err != nil || now.Build != v.Build {
		t.Fatalf("a failed update left another build live: %+v %v", now, err)
	}
	if w := request(s, "GET", "/v1/apps/"+v.ID+"/builds/"+shown); w.Code != 404 {
		t.Fatal("the unrecorded build was kept", w.Code)
	}
	next, err := update(nil)
	if err != nil || next.Build != shown {
		t.Fatal(next, err)
	}
	if got := changes(); len(got) != 1 || got[0] != event(next.Build) {
		t.Fatalf("updating: %q", got)
	}
	var dropped string
	if _, err = s.Import(t.Context(), "Other", "other", filepath.Join(folder, "project"), filepath.Join(folder, "app"), func(app App) error { dropped = app.ID; return lost }); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	if got := changes(); len(got) != 2 || !strings.Contains(got[0], dropped) || got[1] != `{"app":"`+dropped+`","deleted":true}` {
		t.Fatalf("failed installation: %q", got)
	}
}

func TestChangesAreAnnouncedInTheOrderTheyWereSaved(t *testing.T) {
	s, _ := testStore(t)
	v := newTestApp(t, s)
	last, builds := int64(0), 0
	var wrong []Change
	s.OnChange(func(change Change) {
		if change.Position == nil || *change.Position < last {
			wrong = append(wrong, change)
			return
		}
		if *change.Position == last {
			builds++
		}
		last = *change.Position
	})
	folder := writeTree(t, t.TempDir(), map[string]string{"index.html": "one"})
	var work sync.WaitGroup
	for range 4 {
		work.Go(func() {
			for range 10 {
				if _, err := writeTestRecord(s, t.Context(), v.ID, recordSnapshot{Value: json.RawMessage(`{}`)}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	work.Go(func() {
		for range 5 {
			if _, err := s.PublishFiles(t.Context(), v.ID, folder, "."); err != nil {
				t.Error(err)
			}
		}
	})
	work.Wait()
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	if len(wrong) != 0 || last != 40 || builds != 5 {
		t.Fatalf("out of order: %+v, last position %d, %d builds", wrong, last, builds)
	}
}
