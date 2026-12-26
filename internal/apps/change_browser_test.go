package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"kami/internal/approvals"
)

// Changing, undoing, restoring and deleting an App in the web client, with the real App and
// approval routes. The script plays the chats and the coding agent. Opt-in, like the other
// checks in a browser.
func TestAppChangeBrowser(t *testing.T) {
	if os.Getenv("RUN_APPS_BROWSER") != "1" {
		t.Skip("set RUN_APPS_BROWSER=1 after installing the test dependencies of frontend and desktop")
	}
	s, err := Open(filepath.Join(t.TempDir(), "apps.sqlite"), filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	var mu sync.Mutex
	events := []string{}
	tell := func(kind string, data any) {
		line, _ := json.Marshal(map[string]any{"type": kind, "data": data})
		mu.Lock()
		defer mu.Unlock()
		events = append(events, string(line))
	}
	desk, err := approvals.Open(approvals.Options{Path: filepath.Join(t.TempDir(), "approvals.sqlite"),
		Changed: func(approvals.Request, bool) { tell("waiting.changed", struct{}{}) },
		Report:  func(context.Context, approvals.Request) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = desk.Close(context.Background()) })
	s.UseApprovals(desk, func() approvals.Origin { return approvals.Origin{Chat: "11111111-1111-4111-8111-111111111111"} })
	if err := desk.Start(); err != nil {
		t.Fatal(err)
	}
	s.OnChange(func(c Change) { tell("apps.changed", c) })

	mux := http.NewServeMux()
	mux.Handle("/v1/apps", s.Handler())
	mux.Handle("/v1/apps/", s.Handler())
	mux.Handle(approvals.Path+"/", desk.Handler())
	mux.HandleFunc("GET /v1/waiting", func(w http.ResponseWriter, _ *http.Request) {
		waiting, err := desk.Waiting()
		respond(w, map[string]any{"approvals": waiting}, err)
	})
	// What the script needs of a Host besides: its events, and an agent's work on an App.
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		respond(w, events, nil)
		events = []string{}
	})
	mux.HandleFunc("POST /publish/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ HTML, Source string }
		err := decode(w, r, &in)
		app, getErr := s.Get(r.Context(), r.PathValue("id"))
		if err == nil {
			err = getErr
		}
		for name, text := range map[string]string{"source.txt": in.Source, "dist/index.html": in.HTML} {
			file := filepath.Join(app.ProjectPath, name)
			if err == nil {
				err = os.MkdirAll(filepath.Dir(file), 0700)
			}
			if err == nil {
				err = os.WriteFile(file, []byte(text), 0600)
			}
		}
		if err == nil {
			app, err = s.PublishFiles(r.Context(), app.ID, app.ProjectPath, "dist")
		}
		respond(w, app, err)
	})
	mux.HandleFunc("GET /source/{id}", func(w http.ResponseWriter, r *http.Request) {
		app, err := s.Get(r.Context(), r.PathValue("id"))
		respond(w, map[string]string{"source": readText(filepath.Join(app.ProjectPath, "source.txt"))}, err)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	script, _ := filepath.Abs("../../frontend/tests/appChangeBrowser.cjs")
	cmd := exec.CommandContext(t.Context(), "node", script)
	cmd.Env = append(os.Environ(), "APPS_BACKEND="+server.URL)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(fmt.Errorf("the browser journey failed: %w", err))
	}
}
