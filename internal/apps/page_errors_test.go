package apps

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pageCall(t *testing.T, s *Store, method, path, body string, status int) string {
	t.Helper()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	if w.Code != status {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	return w.Body.String()
}

func TestPageErrorsAreCountedKeptPerAppAndLimited(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "apps.db")
	s, err := Open(path, filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	one, _ := s.Create(t.Context(), "Budget", "")
	two, _ := s.Create(t.Context(), "Other", "")
	routes := "/v1/apps/" + one.ID + "/errors"
	for range 3 {
		pageCall(t, s, http.MethodPost, routes, `{"build":"b1","message":"TypeError: total is not a function","detail":"app.js:3:1"}`, 200)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(path, filepath.Join(root, "projects")); err != nil { // They survive a restart.
		t.Fatal(err)
	}
	defer s.Close()
	found, err := s.PageErrors(t.Context(), one.ID)
	if err != nil || len(found) != 1 || found[0].Count != 3 || found[0].Detail != "app.js:3:1" || found[0].FirstAt >= found[0].LastAt {
		t.Fatalf("%+v %v", found, err)
	}
	for n := range 25 {
		pageCall(t, s, http.MethodPost, routes, fmt.Sprintf(`{"build":"b2","message":"error %d","detail":""}`, n), 200)
	}
	var listed struct{ Errors []PageError }
	if err := json.Unmarshal([]byte(pageCall(t, s, http.MethodGet, routes, "", 200)), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Errors) != keptPageErrors || listed.Errors[0].Message != "error 24" || listed.Errors[19].Message != "error 5" {
		t.Fatalf("%+v", listed)
	}
	if body := pageCall(t, s, http.MethodGet, "/v1/apps/"+two.ID+"/errors", "", 200); body != "{\"errors\":[]}\n" {
		t.Fatal(body)
	}
	pageCall(t, s, http.MethodPost, routes, `{"build":"b","message":" "}`, 400)
	pageCall(t, s, http.MethodPost, "/v1/apps/6d1f3c1e-0000-4000-8000-000000000000/errors", `{"message":"x"}`, 404)
	if err := s.Delete(t.Context(), one.ID); err != nil {
		t.Fatal(err)
	}
	pageCall(t, s, http.MethodGet, routes, "", 404)
}

func TestPresentationComesFromTheLiveBuildAndForgivesMistakes(t *testing.T) {
	root := t.TempDir()
	s, err := Open(filepath.Join(root, "apps.db"), filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	app, _ := s.Create(t.Context(), "Budget", "")
	project := t.TempDir()
	os.WriteFile(filepath.Join(project, "index.html"), []byte("<html><head></head><body>Budget</body></html>"), 0600)
	for _, step := range []struct{ manifest, want string }{
		{"", ""},
		{`{"name":"Lisbon","icon":"wallet","accent":"#0A7f5C","titleBar":"floating","network":[]}`, `{"name":"Lisbon","icon":"wallet","accent":"#0A7f5C","titleBar":"floating"}`},
		{`{"name":7,"accent":"red; }","titleBar":"mine","icon":"wallet"}`, `{"icon":"wallet"}`},
		{`{broken`, ""},
		{`[]`, ""},
	} {
		if step.manifest != "" {
			os.WriteFile(filepath.Join(project, "kami.json"), []byte(step.manifest), 0600)
		}
		if _, err := s.PublishFiles(t.Context(), app.ID, project, "."); err != nil {
			t.Fatal(err)
		}
		var view struct {
			HTML         string
			Presentation json.RawMessage
		}
		if err := json.Unmarshal([]byte(pageCall(t, s, http.MethodGet, "/v1/apps/"+app.ID+"/view", "", 200)), &view); err != nil {
			t.Fatal(err)
		}
		if string(view.Presentation) != step.want || !strings.Contains(view.HTML, "Budget") {
			t.Fatalf("%s: got %s", step.manifest, view.Presentation)
		}
	}
	// An edit counts only once it is published.
	os.WriteFile(filepath.Join(project, "kami.json"), []byte(`{"accent":"#123456"}`), 0600)
	if look, err := s.Presentation(t.Context(), app.ID); err != nil || look != nil {
		t.Fatalf("%+v %v", look, err)
	}
}
