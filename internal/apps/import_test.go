package apps

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestImportOriginFailureRemovesOnlyNewApplication(t *testing.T) {
	s, _ := testStore(t)
	keep, err := s.Create(t.Context(), "Existing", "other")
	if err != nil {
		t.Fatal(err)
	}
	project, app := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "build.sh"), []byte("#!/bin/sh\necho build\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "index.html"), []byte("<h1>Imported</h1>"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Import(t.Context(), "New", "other", project, app, func(v App) error {
		if !v.Published {
			t.Fatal("source/app not ready before saving origin")
		}
		info, e := os.Stat(filepath.Join(v.ProjectPath, "build.sh"))
		if e != nil || info.Mode().Perm()&0100 == 0 {
			t.Fatal("source executable bit lost", info, e)
		}
		return errors.New("origin write failed")
	})
	if err == nil {
		t.Fatal("expected failure")
	}
	rows, err := s.List(t.Context())
	if err != nil || len(rows) != 1 || rows[0].ID != keep.ID {
		t.Fatal(rows, err)
	}
	projects, err := os.ReadDir(s.projectsRoot)
	if err != nil || len(projects) != 1 || projects[0].Name() != keep.ID {
		t.Fatal(projects, err)
	}
	apps, err := os.ReadDir(s.appRoot)
	if err != nil || len(apps) != 0 {
		t.Fatal(apps, err)
	}
}
