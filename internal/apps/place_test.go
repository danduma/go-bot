package apps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnAppKeepsItsTopicAndLiveLine(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "apps.db")
	open := func() *Store {
		s, err := Open(path, filepath.Join(root, "projects"))
		if err != nil {
			t.Fatal(err)
		}
		s.CheckTopic = func(slug string) error {
			if slug != "travel" {
				return errors.New("no such topic")
			}
			return nil
		}
		return s
	}
	s := open()
	var changes int
	s.OnChange(func(Change) { changes++ })
	budget, err := s.Create(t.Context(), "Budget", "finance")
	if err != nil {
		t.Fatal(err)
	}
	notes, _ := s.Create(t.Context(), "Notes", "") // The newer app is listed first.
	route := "/v1/apps/" + budget.ID
	pageCall(t, s, http.MethodPatch, route, `{"topic":"travel"}`, 200)
	before := changes
	pageCall(t, s, http.MethodPut, route+"/tile", `{"text":"  €420\n left "}`, 200)
	if changes != before+1 {
		t.Fatalf("the live line was announced %d times", changes-before)
	}
	pageCall(t, s, http.MethodPut, route+"/tile", `{"text":"€420 left"}`, 200)
	if changes != before+1 {
		t.Fatal("the same line was announced again")
	}
	// Neither an unknown topic nor a client's old copy of the app moves it.
	pageCall(t, s, http.MethodPatch, route, `{"topic":"archived"}`, 400)
	pageCall(t, s, http.MethodPatch, route, `{}`, 400)
	pageCall(t, s, http.MethodPatch, "/v1/apps/6d1f3c1e-0000-4000-8000-000000000000", `{"topic":""}`, 404)
	stale, _ := json.Marshal(budget)
	pageCall(t, s, http.MethodPut, route, string(stale), 200)
	pageCall(t, s, http.MethodPut, "/v1/apps/"+notes.ID+"/tile", `{"text":"`+strings.Repeat("ä", 60)+`"}`, 200)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	got, err := s.Get(t.Context(), budget.ID)
	if err != nil || got.Topic != "travel" || got.Tile != "€420 left" {
		t.Fatalf("%+v %v", got, err)
	}
	list, err := s.List(t.Context())
	if err != nil || len(list) != 2 || list[0].ID != budget.ID || list[1].Tile != strings.Repeat("ä", 40) {
		t.Fatalf("%+v %v", list, err) // A live line does not move an app; the later rename of Budget did.
	}
	pageCall(t, s, http.MethodPatch, route, `{"topic":""}`, 200)
	pageCall(t, s, http.MethodPut, route+"/tile", `{"text":""}`, 200)
	if got, _ = s.Get(t.Context(), budget.ID); got.Topic != "" || got.Tile != "" {
		t.Fatalf("%+v", got)
	}
	if err := s.Delete(t.Context(), budget.ID); err != nil {
		t.Fatal(err)
	}
	pageCall(t, s, http.MethodPut, route+"/tile", `{"text":"x"}`, 404)
}

func TestTheListTellsHowAPublishedAppLooks(t *testing.T) {
	s, _ := testStore(t)
	app, err := s.Create(t.Context(), "Budget", "")
	if err != nil {
		t.Fatal(err)
	}
	publishPlaceApp(t, s, app, `{"icon":"wallet","accent":"#0a7f5c"}`)
	list, err := s.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Presentation == nil || list[0].Presentation.Icon != "wallet" || list[0].Presentation.Accent != "#0a7f5c" {
		t.Fatalf("%+v %v", list, err)
	}
}

func publishPlaceApp(t *testing.T, s *Store, app App, manifest string) {
	t.Helper()
	for name, text := range map[string]string{"index.html": "<html><head></head><body>Budget</body></html>", "kami.json": manifest} {
		if err := os.WriteFile(filepath.Join(app.ProjectPath, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.PublishFiles(t.Context(), app.ID, app.ProjectPath, "."); err != nil {
		t.Fatal(err)
	}
}

// The web client against the real routes. Opt-in, like the other checks in a browser.
func TestAppPlacesBrowser(t *testing.T) {
	if os.Getenv("RUN_APPS_BROWSER") != "1" {
		t.Skip("set RUN_APPS_BROWSER=1 after installing the test dependencies of frontend and desktop")
	}
	s, err := Open(filepath.Join(t.TempDir(), "apps.sqlite"), filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.CheckTopic = func(slug string) error {
		if slug != "travel" && slug != "work" {
			return errors.New("no such topic")
		}
		return nil
	}
	for _, app := range []struct {
		title, kind, topic string
		pinned             bool
	}{{"Budget", "finance", "travel", true}, {"Training", "health", "", true}, {"Weather", "dashboard", "", true}, {"Reading list", "reading", "travel", false}, {"Notes", "other", "", false}} {
		made, err := s.CreateIn(t.Context(), app.title, app.kind, app.topic)
		if err != nil {
			t.Fatal(err)
		}
		page := "<html><head></head><body><h1>" + app.title + "</h1></body></html>"
		if app.pinned {
			page = `<html><head></head><body><h1>` + app.title + `</h1><button>Spend</button><script>kami.tile.set('62 € left');document.querySelector('button').onclick=()=>kami.tile.set('40 € left')</script></body></html>`
		}
		if _, err := s.PublishFiles(t.Context(), made.ID, writeTree(t, t.TempDir(), map[string]string{"index.html": page, "kami.json": `{"accent":"#2f7d6b"}`}), "."); err != nil {
			t.Fatal(err)
		}
		made.Pinned = app.pinned // A new App is pinned.
		if _, err := s.Update(t.Context(), made); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	script, _ := filepath.Abs("../../frontend/tests/appPlacesBrowser.cjs")
	cmd := exec.CommandContext(t.Context(), "node", script)
	cmd.Env = append(os.Environ(), "APPS_BACKEND="+server.URL)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}
