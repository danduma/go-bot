package agentfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAViewCanBeKeptInsideAFolder(t *testing.T) {
	root := t.TempDir()
	inside, private := filepath.Join(root, "workspaces", "chat"), filepath.Join(root, "private")
	for _, folder := range []string{inside, private, filepath.Join(root, "workspaces-old")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{filepath.Join(inside, "note"): "milk", filepath.Join(private, "key"): "secret", filepath.Join(root, "workspaces-old", "x"): "old"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"link": private, "file": filepath.Join(private, "key"), "own": filepath.Join(inside, "note"), "nowhere": filepath.Join(private, "none")} {
		if err := os.Symlink(target, filepath.Join(inside, name)); err != nil {
			t.Fatal(err)
		}
	}
	view := ContainerView{DefaultWorkdir: inside, Limit: func(path string) (string, error) { return Inside(filepath.Join(root, "workspaces"), path) }}
	for _, path := range []string{private, filepath.Join(private, "key"), "../../private/key", "link", "link/key", "link/new/file", "file", "nowhere", "/", root, filepath.Join(root, "workspaces-old", "x")} {
		_, read := view.ReadFile(path, 10)
		_, list := view.List(path, 10)
		_, search := view.Search(t.Context(), SearchOptions{Path: path, Pattern: ".", MaxMatches: 5})
		_, write := view.WriteFile(path, []byte("x"))
		_, edit := view.EditFile(path, "s", "t", "", false, 100)
		for tool, err := range map[string]error{"read": read, "list": list, "search": search, "write": write, "edit": edit} {
			if !errors.Is(err, ErrOutside) || strings.Contains(err.Error(), root) && !strings.Contains(path, root) {
				t.Errorf("%s %s: %v", tool, path, err)
			}
		}
	}
	for _, path := range []string{"note", "own", filepath.Join(inside, "note"), "../chat/note"} {
		if got, err := view.ReadFile(path, 10); err != nil || string(got.Content) != "milk" {
			t.Errorf("%s: %q, %v", path, got.Content, err)
		}
	}
	if _, err := view.WriteFile("new/folder/file", []byte("x")); err != nil {
		t.Error(err)
	}
	if got, err := view.Search(t.Context(), SearchOptions{Pattern: "milk|secret", MaxMatches: 5}); err != nil || len(got.Matches) != 1 {
		t.Error(got, err)
	}
	if got, err := (ContainerView{DefaultWorkdir: inside}).ReadFile("file", 10); err != nil || string(got.Content) != "secret" {
		t.Error("the ordinary view has a limit", err)
	}
}
