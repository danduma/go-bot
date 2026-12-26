package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/internal/approvals"
)

// change writes the App's source, builds it into dist and publishes that.
func change(t *testing.T, s *Store, app App, source map[string]string) App {
	t.Helper()
	writeTree(t, app.ProjectPath, source)
	page := ""
	for _, name := range []string{"totals.js", "dark.js", "export.js"} {
		page += readText(filepath.Join(app.ProjectPath, name))
	}
	writeTree(t, app.ProjectPath, map[string]string{"dist/index.html": "<h1>" + page + "</h1>"})
	published, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "dist")
	if err != nil {
		t.Fatal(err)
	}
	return published
}

func page(t *testing.T, s *Store, app App) string {
	t.Helper()
	live, err := s.Application(t.Context(), app.ID)
	if err != nil {
		t.Fatal(err)
	}
	return live.HTML
}

func put(t *testing.T, s *Store, app App, id, value string) {
	t.Helper()
	if _, err := s.WriteRecords(t.Context(), app.ID, []RecordMutation{recordEdit(t.Name()+id+value, "put", "meals", id, value)}); err != nil {
		t.Fatal(err)
	}
}

func meals(t *testing.T, s *Store, app App) string {
	t.Helper()
	list, err := s.ListRecords(t.Context(), app.ID, "meals", RecordListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out := ""
	for _, r := range list {
		out += r.ID + string(r.Value) + " "
	}
	return out
}

func TestAnUndoneChangeStaysOutOfTheNextOne(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Budget", "")
	first := change(t, s, app, map[string]string{"totals.js": "totals", "AGENTS.md": "Amounts in euros."})
	if first.Undo != "" {
		t.Fatal("a first build cannot be undone", first.Undo)
	}
	if _, err := s.Undo(t.Context(), app.ID, first.Build, approvals.Origin{}); !errors.Is(err, ErrNothingToUndo) {
		t.Fatal(err)
	}
	put(t, s, app, "1", `{"n":1}`)
	second := change(t, s, app, map[string]string{"dark.js": "dark", "src/theme/dark.css": "black", "totals.js": "darktotals"})
	if second.Undo != first.Build {
		t.Fatalf("%+v", second)
	}
	put(t, s, app, "2", `{"n":2}`)
	// Installed packages and the project's history are nobody's to undo. Neither is the folder
	// itself: a running CLI works in it.
	writeTree(t, app.ProjectPath, map[string]string{"node_modules/react/index.js": "react", ".git/HEAD": "ref", "unpublished.js": "half done"})
	folder, err := os.Stat(app.ProjectPath)
	if err != nil {
		t.Fatal(err)
	}

	var told []string
	s.Undone = func(_ context.Context, app App, build string, by approvals.Origin) {
		told = append(told, app.Build+" "+build+" "+by.Chat)
	}
	undone, err := s.Undo(t.Context(), app.ID, second.Build, approvals.Origin{Chat: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	if undone.Build != first.Build || undone.Undo != "" || undone.Position != 2 || undone.UpdatedAt <= second.UpdatedAt {
		t.Fatalf("%+v", undone)
	}
	if len(told) != 1 || told[0] != first.Build+" "+second.Build+" chat" {
		t.Fatal(told)
	}
	if got := page(t, s, app); !strings.Contains(got, "<h1>totals</h1>") {
		t.Fatal(got)
	}
	for name, want := range map[string]string{"totals.js": "totals", "AGENTS.md": "Amounts in euros.", "dist/index.html": "<h1>totals</h1>", "dark.js": "", "src/theme/dark.css": "",
		"unpublished.js": "", "node_modules/react/index.js": "react", ".git/HEAD": "ref"} {
		if got := readText(filepath.Join(app.ProjectPath, name)); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(app.ProjectPath, "src")); !errors.Is(err, os.ErrNotExist) {
		t.Error("an empty folder of the undone change is left", err)
	}
	if now, err := os.Stat(app.ProjectPath); err != nil || !os.SameFile(folder, now) {
		t.Error("the project is another folder", err)
	}
	if got := meals(t, s, app); got != `1{"n":1} 2{"n":2} ` {
		t.Error("undoing the code changed the records:", got)
	}
	// A second tap, from a client that has not heard yet, undoes nothing more.
	if _, err := s.Undo(t.Context(), app.ID, second.Build, approvals.Origin{}); !errors.Is(err, ErrBuildChanged) {
		t.Fatal(err)
	}
	// A page that is still open keeps its files.
	if _, err := s.Build(t.Context(), app.ID, second.Build); err != nil {
		t.Fatal(err)
	}

	third := change(t, s, app, map[string]string{"export.js": "export"})
	if got := page(t, s, app); !strings.Contains(got, "<h1>totalsexport</h1>") {
		t.Fatal("the undone change is back:", got)
	}
	if third.Undo != first.Build {
		t.Fatal("undo would go to the undone build", third.Undo)
	}
	if again, err := s.Undo(t.Context(), app.ID, "", approvals.Origin{}); err != nil || again.Build != first.Build {
		t.Fatal(again, err)
	}
	builds, err := s.Builds(t.Context(), app.ID)
	if err != nil || len(builds) != 3 || !builds[0].Live || builds[0].ID != first.Build || builds[0].UndoneAt != "" || builds[1].UndoneAt == "" || builds[2].UndoneAt == "" {
		t.Fatalf("%+v %v", builds, err)
	}
}

func TestSeveralChangesCanBeUndoneInTurn(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Budget", "")
	var published []App
	for i := range 4 {
		published = append(published, change(t, s, app, map[string]string{"totals.js": fmt.Sprint("version ", i)}))
	}
	for i := 3; i > 0; i-- {
		undone, err := s.Undo(t.Context(), app.ID, published[i].Build, approvals.Origin{})
		if err != nil || undone.Build != published[i-1].Build || readText(filepath.Join(app.ProjectPath, "totals.js")) != fmt.Sprint("version ", i-1) {
			t.Fatalf("%+v %v", undone, err)
		}
	}
	if _, err := s.Undo(t.Context(), app.ID, "", approvals.Origin{}); !errors.Is(err, ErrNothingToUndo) {
		t.Fatal(err)
	}
}

func TestUndoRestoresLinksModesAndKinds(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Budget", "")
	at := func(name string) string { return filepath.Join(app.ProjectPath, name) }
	writeTree(t, app.ProjectPath, map[string]string{"build.sh": "run", "lib": "a file", "shared/a.js": "a"})
	if err := errors.Join(os.Chmod(at("build.sh"), 0o700), os.Symlink("shared/a.js", at("a.js"))); err != nil {
		t.Fatal(err)
	}
	change(t, s, app, map[string]string{"totals.js": "one"})
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{"a.js": "not the App's"})
	if err := errors.Join(os.Chmod(at("build.sh"), 0o600), os.Remove(at("lib")), os.Remove(at("a.js")), os.RemoveAll(at("shared")), os.Symlink(outside, at("shared"))); err != nil {
		t.Fatal(err)
	}
	writeTree(t, app.ProjectPath, map[string]string{"lib/index.js": "a folder", "a.js": "a copy"})
	change(t, s, app, map[string]string{"totals.js": "two"})
	if _, err := s.Undo(t.Context(), app.ID, "", approvals.Origin{}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(at("build.sh"))
	if err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Error(info, err)
	}
	if link, err := os.Readlink(at("a.js")); err != nil || link != "shared/a.js" {
		t.Error(link, err)
	}
	if readText(at("lib")) != "a file" || readText(at("shared/a.js")) != "a" || readText(filepath.Join(outside, "a.js")) != "not the App's" {
		t.Error("the files are wrong")
	}
}

// The Host can stop after the older build went live and before its source is back.
func TestOpenFinishesAnInterruptedUndo(t *testing.T) {
	folder := t.TempDir()
	database, projects := filepath.Join(folder, "apps.db"), filepath.Join(folder, "projects")
	s, err := Open(database, projects)
	if err != nil {
		t.Fatal(err)
	}
	app, _ := s.Create(t.Context(), "Budget", "")
	first := change(t, s, app, map[string]string{"totals.js": "totals"})
	change(t, s, app, map[string]string{"totals.js": "changed", "dark.js": "dark"})
	index, err := s.index(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	after, _, err := index.undo(now(), index.Builds[0].Source)
	if err == nil {
		err = errors.Join(s.writeIndex(app.ID, after), os.Remove(filepath.Join(app.ProjectPath, "totals.js")), s.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
	if s, err = Open(database, projects); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	live, err := s.Get(t.Context(), app.ID)
	if err != nil || live.Build != first.Build || readText(filepath.Join(app.ProjectPath, "totals.js")) != "totals" || readText(filepath.Join(app.ProjectPath, "dark.js")) != "" {
		t.Fatalf("%+v %v", live, err)
	}
	if index, err = s.index(app.ID); err != nil || index.Restoring {
		t.Fatal(index, err)
	}
}

func TestAnUndoThatFailsChangesNothing(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Budget", "")
	change(t, s, app, map[string]string{"totals.js": "totals"})
	second := change(t, s, app, map[string]string{"totals.js": "changed", "dark.js": "dark"})
	index, err := s.index(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	files, err := s.sourceFiles(app.ID, index.Builds[1].Source)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Path == "totals.js" { // The disk lost it.
			if err := os.Remove(s.blobPath(app.ID, file.SHA256)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := s.Undo(t.Context(), app.ID, "", approvals.Origin{}); err == nil {
		t.Fatal("undone without its source")
	}
	live, err := s.Get(t.Context(), app.ID)
	if err != nil || live.Build != second.Build || readText(filepath.Join(app.ProjectPath, "totals.js")) != "changed" || readText(filepath.Join(app.ProjectPath, "dark.js")) != "dark" {
		t.Fatalf("%+v %v", live, err)
	}
}

type appDesk struct {
	*approvals.Service
	*testing.T
	store   *Store
	reports chan approvals.Request
}

func newAppDesk(t *testing.T, s *Store) *appDesk {
	t.Helper()
	d := &appDesk{T: t, store: s, reports: make(chan approvals.Request, 8)}
	var err error
	d.Service, err = approvals.Open(approvals.Options{Path: filepath.Join(t.TempDir(), "approvals.sqlite"), Report: func(_ context.Context, r approvals.Request) error { d.reports <- r; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close(context.Background()) })
	s.UseApprovals(d.Service, func() approvals.Origin { return approvals.Origin{Chat: "main"} })
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *appDesk) answer(r approvals.Request, allow bool, want string) approvals.Request {
	d.Helper()
	if _, err := d.Answer(r.ID, r.Hash, allow); err != nil {
		d.Fatal(err)
	}
	select {
	case report := <-d.reports:
		if report.ID != r.ID || report.State != want {
			d.Fatalf("%+v, want %s", report, want)
		}
		return report
	case <-time.After(5 * time.Second):
		d.Fatal("no outcome")
		return r
	}
}

func (d *appDesk) call(method, path, body string, status int) AppRequest {
	d.Helper()
	w := httptest.NewRecorder()
	d.store.Handler().ServeHTTP(w, httptest.NewRequest(method, "/v1/apps/"+path, strings.NewReader(body)))
	if w.Code != status {
		d.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	var out AppRequest
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		d.Fatal(err)
	}
	return out
}

func TestOldRecordsReplaceTheCurrentOnesOnlyAfterTheOwnersTap(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Meals", "")
	desk := newAppDesk(t, s)
	put(t, s, app, "same", `{"n":0}`)
	put(t, s, app, "changed", `{"n":1}`)
	put(t, s, app, "deleted", `{"n":2}`)
	change(t, s, app, map[string]string{"totals.js": "one"})
	put(t, s, app, "changed", `{"n":10,"more":true}`)
	put(t, s, app, "new", `{"n":3}`)
	if _, err := s.WriteRecords(t.Context(), app.ID, []RecordMutation{recordEdit("gone", "delete", "meals", "deleted", "")}); err != nil {
		t.Fatal(err)
	}
	before := meals(t, s, app)
	position, _ := s.RecordPosition(t.Context(), app.ID)
	builds, err := s.Builds(t.Context(), app.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"build":"` + builds[0].ID + `"}`

	asked := desk.call("POST", app.ID+"/records/restore", body, http.StatusAccepted)
	if !asked.Pending || asked.Approval == nil || asked.Approval.Chat != app.Chat || !strings.Contains(asked.Approval.Detail, "3 records") {
		t.Fatalf("%+v", asked)
	}
	if again := desk.call("POST", app.ID+"/records/restore", body, http.StatusAccepted); again.Approval.ID != asked.Approval.ID {
		t.Fatal("a second card for the same request")
	}
	if meals(t, s, app) != before {
		t.Fatal("changed without the owner")
	}
	desk.answer(*asked.Approval, false, approvals.Refused)
	if meals(t, s, app) != before {
		t.Fatal("changed although the owner refused")
	}
	asked = desk.call("POST", app.ID+"/records/restore", body, http.StatusAccepted)
	desk.answer(*asked.Approval, true, approvals.Done)
	if got := meals(t, s, app); got != `changed{"n":1} deleted{"n":2} same{"n":0} ` {
		t.Fatal(got)
	}
	// Other devices learn of it from the feed, as of any other change.
	feed, err := s.RecordChanges(t.Context(), app.ID, position, 0)
	if err != nil || len(feed.Changes) != 3 {
		t.Fatalf("%+v %v", feed, err)
	}
	for _, c := range feed.Changes {
		if c.Record.Deleted != (c.Record.ID == "new") {
			t.Errorf("%+v", c)
		}
	}
	// The app goes on from there.
	put(t, s, app, "deleted", `{"n":4}`)
	if got := meals(t, s, app); !strings.Contains(got, `deleted{"n":4}`) {
		t.Fatal(got)
	}
	desk.call("POST", app.ID+"/records/restore", `{"build":"`+strings.Repeat("0", 64)+`"}`, http.StatusNotFound)
	desk.call("POST", app.ID+"/records/restore", `{}`, http.StatusBadRequest)
}

func TestACopyThatIsGoneIsNotRestored(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Meals", "")
	desk := newAppDesk(t, s)
	put(t, s, app, "1", `{"n":1}`)
	first := change(t, s, app, map[string]string{"totals.js": "first"})
	asked, err := s.RequestRecordRestore(t.Context(), app.ID, first.Build, approvals.Origin{Chat: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	put(t, s, app, "2", `{"n":2}`)
	for i := range keptBuilds {
		change(t, s, app, map[string]string{"totals.js": fmt.Sprint(i)})
	}
	desk.answer(*asked.Approval, true, approvals.Failed)
	if got := meals(t, s, app); got != `1{"n":1} 2{"n":2} ` {
		t.Fatal(got)
	}
}

func TestDeletingAnAppWithItsRecordsWaitsForTheOwner(t *testing.T) {
	s, _ := testStore(t)
	desk := newAppDesk(t, s)
	withRecords, _ := s.Create(t.Context(), "Meals", "")
	put(t, s, withRecords, "1", `{"n":1}`)
	withUpload, _ := s.Create(t.Context(), "Photos", "")
	if _, err := s.ImportAsset(t.Context(), withUpload.ID, "notes.txt", strings.NewReader("synthetic")); err != nil {
		t.Fatal(err)
	}
	for _, app := range []App{withRecords, withUpload} {
		asked := desk.call("DELETE", app.ID, "", http.StatusAccepted)
		if !asked.Pending || asked.Deleted || asked.Approval == nil || asked.Approval.Chat != "main" {
			t.Fatalf("%+v", asked)
		}
		if again := desk.call("DELETE", app.ID, "", http.StatusAccepted); again.Approval.ID != asked.Approval.ID {
			t.Fatal("a second card for the same request")
		}
		desk.answer(*asked.Approval, false, approvals.Refused)
		if _, err := s.Get(t.Context(), app.ID); err != nil {
			t.Fatal("deleted although the owner refused", err)
		}
		asked = desk.call("DELETE", app.ID, "", http.StatusAccepted)
		desk.answer(*asked.Approval, true, approvals.Done)
		if _, err := s.Get(t.Context(), app.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		if again := desk.call("DELETE", app.ID, "", http.StatusOK); !again.Deleted {
			t.Fatalf("%+v", again)
		}
	}
	// The owner's own button is enough for one that holds nothing of theirs, but not a model's word.
	game, _ := s.Create(t.Context(), "Game", "game")
	change(t, s, game, map[string]string{"totals.js": "play"})
	asked, err := s.RequestDelete(t.Context(), game.ID, approvals.Origin{Chat: "chat"}, false)
	if err != nil || !asked.Pending || asked.Approval.Chat != "chat" {
		t.Fatalf("%+v %v", asked, err)
	}
	if done := desk.call("DELETE", game.ID, "", http.StatusOK); !done.Deleted {
		t.Fatalf("%+v", done)
	}
}

func TestUndoOverHTTP(t *testing.T) {
	s, _ := testStore(t)
	app, _ := s.Create(t.Context(), "Budget", "")
	call := func(method, path, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(method, "/v1/apps/"+path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	if got := call("GET", app.ID+"/builds", "", 200); strings.TrimSpace(got) != `{"builds":[]}` {
		t.Fatal(got)
	}
	first := change(t, s, app, map[string]string{"totals.js": "one"})
	call("POST", app.ID+"/undo", `{"build":"`+first.Build+`"}`, 409)
	second := change(t, s, app, map[string]string{"totals.js": "two"})
	call("POST", app.ID+"/undo", `{}`, 400) // Say what is on the screen, so that two taps undo once.
	if got := call("POST", app.ID+"/undo", `{"build":"`+second.Build+`"}`, 200); !strings.Contains(got, `"build":"`+first.Build+`"`) {
		t.Fatal(got)
	}
	if got := call("POST", app.ID+"/undo", `{"build":"`+second.Build+`"}`, 409); !strings.Contains(got, "app_build_changed") {
		t.Fatal(got)
	}
	call("POST", "6d1f3c1e-0000-4000-8000-000000000000/undo", `{"build":"`+second.Build+`"}`, 404)
}
