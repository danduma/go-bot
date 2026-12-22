package spaces

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTree(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func readText(path string) string {
	raw, _ := os.ReadFile(path)
	return string(raw)
}

func TestReplaceKeepsEditedSourceWhenRecordingFails(t *testing.T) {
	s, _ := testStore(t)
	v, err := s.Create(t.Context(), "Trip", "travel")
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, v.ProjectPath, map[string]string{"main.js": "edited"})
	next := writeTree(t, t.TempDir(), map[string]string{"project/main.js": "second", "app/index.html": "<h1>second</h1>"})
	replace := func(record func(Space) error) error {
		_, err := s.Replace(t.Context(), v.ID, filepath.Join(next, "project"), filepath.Join(next, "app"), record)
		return err
	}
	lost := errors.New("not recorded")
	source, previous := filepath.Join(v.ProjectPath, "main.js"), filepath.Join(s.PreviousSource(v.ID), "main.js")
	for range 2 {
		if err := replace(func(Space) error { return lost }); !errors.Is(err, lost) || readText(source) != "edited" {
			t.Fatalf("failed replacement: %v, source %q", err, readText(source))
		}
	}
	if err := replace(func(Space) error { return nil }); err != nil || readText(source) != "second" || readText(previous) != "edited" {
		t.Fatalf("replacement: %v, source %q, previous %q", err, readText(source), readText(previous))
	}
	page, err := s.Application(t.Context(), v.ID)
	if err != nil || !strings.Contains(page.HTML, "second") {
		t.Fatalf("page %q %v", page.HTML, err)
	}
	left, _ := filepath.Glob(filepath.Join(s.appRoot, v.ID, "*source*"))
	if len(left) != 1 {
		t.Fatalf("leftovers: %v", left)
	}
}

func TestOpenSettlesInterruptedReplacements(t *testing.T) {
	for name, test := range map[string]struct {
		files            map[string]string // apps/<id>/… after the crash
		current          string
		source, previous string
	}{
		"before the new source": {map[string]string{"replaced-source/main.js": "edited", "previous-source/main.js": "older", "source-1/next/main.js": "second"}, "", "edited", "older"},
		"after the new source":  {map[string]string{"replaced-source/main.js": "edited"}, "second", "edited", ""},
		"after recording":       {map[string]string{"previous-source.new/main.js": "edited", "previous-source/main.js": "older"}, "second", "second", "edited"},
	} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			database, projects := filepath.Join(folder, "spaces.db"), filepath.Join(folder, "projects")
			s, err := Open(database, projects)
			if err != nil {
				t.Fatal(err)
			}
			v, err := s.Create(t.Context(), "Trip", "travel")
			if err != nil {
				t.Fatal(err)
			}
			parent := filepath.Join(s.appRoot, v.ID)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(v.ProjectPath); err != nil {
				t.Fatal(err)
			}
			writeTree(t, parent, test.files)
			if test.current != "" {
				writeTree(t, v.ProjectPath, map[string]string{"main.js": test.current})
			}
			if s, err = Open(database, projects); err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			source, previous := readText(filepath.Join(v.ProjectPath, "main.js")), readText(filepath.Join(s.PreviousSource(v.ID), "main.js"))
			if source != test.source || previous != test.previous {
				t.Fatalf("source %q, previous %q", source, previous)
			}
			for _, pattern := range []string{"replaced-source", "previous-source.new", "source-*"} {
				if left, _ := filepath.Glob(filepath.Join(parent, pattern)); len(left) != 0 {
					t.Fatalf("leftovers: %v", left)
				}
			}
		})
	}
}
