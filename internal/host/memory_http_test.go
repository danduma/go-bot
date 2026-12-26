package host

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kami/harness/memory"
)

func memoryPage(t *testing.T) (*memory.Folder, func(method, path string, body any, into any) int) {
	t.Helper()
	folder := memory.NewFolder(filepath.Join(t.TempDir(), "memory"))
	if err := folder.Prepare(); err != nil {
		t.Fatal(err)
	}
	routes := memoryRoutes(folder)
	return folder, func(method, path string, body any, into any) int {
		t.Helper()
		raw, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(string(raw))))
		if into != nil {
			if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
				t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
			}
		}
		return w.Code
	}
}

func notePath(path string) string { return memoryPath + "/notes?path=" + url.QueryEscape(path) }

func savedNote(t *testing.T, folder *memory.Folder, n memory.Note) string {
	t.Helper()
	path, _, err := folder.Save(t.Context(), n, memory.Source{By: "kami/test", Resource: "kami-session:x#1", Title: "Main chat"})
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMemoryPageKeepsBothVersionsOfANoteChangedTwice(t *testing.T) {
	folder, call := memoryPage(t)
	path := savedNote(t, folder, memory.Note{Type: "Commitment", Title: "Lisbon trip", Description: "Lisbon in March.", Starts: "2031-03-12", Body: "Flight TP1022."})
	var first, saved, now memoryNote
	if code := call("GET", notePath(path), nil, &first); code != 200 || first.Text != "Flight TP1022." || first.Revision == "" || first.Fixed {
		t.Fatalf("read: %d %+v", code, first)
	}
	if code := call("PUT", notePath(path), map[string]string{"text": "Flight TP1019.", "description": first.Description, "revision": first.Revision}, &saved); code != 200 || saved.Text != "Flight TP1019." || saved.Revision == first.Revision {
		t.Fatalf("save: %d %+v", code, saved)
	}
	// The other window still has the first text.
	var problem map[string]string
	if code := call("PUT", notePath(path), map[string]string{"text": "By train.", "description": first.Description, "revision": first.Revision}, &problem); code != 409 || problem["error"] != "memory_changed" {
		t.Fatalf("stale save: %d %v", code, problem)
	}
	if code := call("DELETE", notePath(path)+"&revision="+first.Revision, nil, nil); code != 409 {
		t.Fatalf("stale delete: %d", code)
	}
	if call("GET", notePath(path), nil, &now); now != saved {
		t.Fatalf("a refused change changed the note: %+v", now)
	}
	// What only Kami needs is still in the file.
	raw, err := os.ReadFile(filepath.Join(folder.Root(), path))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"x-starts: \"2031-03-12\"", "kami-session:x#1", "by: owner", "# Lisbon trip", "Lisbon in March."} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("no %q in\n%s", want, raw)
		}
	}
	if code := call("PUT", notePath(path), map[string]string{"text": "By train.", "description": "", "revision": saved.Revision}, &now); code != 200 || now.Text != "By train." || now.Description != "By train." {
		t.Fatalf("save again: %d %+v", code, now)
	}
	if code := call("PUT", notePath(path), map[string]string{"text": "", "revision": now.Revision}, &now); code != 200 || now.Text != "" {
		t.Fatalf("empty: %d %+v", code, now)
	}
}

func TestMemoryPageListsSearchesAndDeletes(t *testing.T) {
	folder, call := memoryPage(t)
	anna := savedNote(t, folder, memory.Note{Type: "Person", Title: "Anna", Body: "Likes night trains."})
	topic := savedNote(t, folder, memory.Note{Type: "Topic", Title: "Travel", Body: "See [Anna](../../people/anna.md)."})
	if err := os.WriteFile(filepath.Join(folder.Root(), "people", "bad.md"), []byte("---\ntitle: [\n---\nBob\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var index struct{ Notes []memoryRow }
	if code := call("GET", memoryPath, nil, &index); code != 200 {
		t.Fatal(code)
	}
	rows := map[string]memoryRow{}
	for _, row := range index.Notes {
		rows[row.Path] = row
	}
	if len(rows) != 5 || rows[anna].Fixed || !rows[topic].Fixed || !rows[memory.CorePath].Fixed || !rows["people/bad.md"].Broken {
		t.Fatalf("index: %+v", rows)
	}
	var found struct {
		Found int
		Notes []struct {
			Path  string
			Lines []string
		}
	}
	if code := call("GET", memoryPath+"/search?q=night+TRAINS", nil, &found); code != 200 || found.Found != 1 || found.Notes[0].Path != anna || !slices.Contains(found.Notes[0].Lines, "Likes night trains.") {
		t.Fatalf("search: %d %+v", code, found)
	}
	if code := call("GET", memoryPath+"/search?q=", nil, &found); code != 200 || len(found.Notes) != 0 {
		t.Fatalf("empty search: %d %+v", code, found)
	}
	for path, want := range map[string]int{topic: 409, memory.CorePath: 409, "../outside.md": 400, "index.md": 400} {
		if code := call("DELETE", notePath(path)+"&revision=x", nil, nil); code != want {
			t.Errorf("delete %s: %d, not %d", path, code, want)
		}
	}
	for range 2 { // The second one asks for what is done already.
		if code := call("DELETE", notePath(anna)+"&revision="+rows[anna].Revision, nil, nil); code != http.StatusNoContent {
			t.Fatalf("delete: %d", code)
		}
	}
	if code := call("GET", notePath(anna), nil, nil); code != 404 {
		t.Fatalf("deleted note: %d", code)
	}
	if n, err := folder.Read(topic); err != nil || strings.Contains(n.Body, "anna.md") {
		t.Fatalf("link to the deleted note: %v %s", err, n.Body)
	}
	// An open editor finds the note gone, and can put its text back.
	edit := map[string]string{"text": "Likes boats.", "title": "Anna", "revision": rows[anna].Revision}
	if code := call("PUT", notePath(anna), edit, nil); code != 404 {
		t.Fatalf("save a deleted note: %d", code)
	}
	var again memoryNote
	edit["revision"] = ""
	if code := call("PUT", notePath(anna), edit, &again); code != 200 || again.Title != "Anna" || again.Type != "Person" || again.Text != "Likes boats." {
		t.Fatalf("put back: %d %+v", code, again)
	}
	// The owner corrects the lines that could not be read.
	if code := call("PUT", notePath("people/bad.md"), map[string]string{"text": "---\ntitle: Bob\n---\nBob is a neighbour.", "revision": rows["people/bad.md"].Revision}, &again); code != 200 || again.Broken || again.Title != "Bob" || again.Text != "Bob is a neighbour." {
		t.Fatalf("correct: %d %+v", code, again)
	}
}

func TestMemoryPageDeletesBesideAFileThatCannotBeRead(t *testing.T) {
	folder, call := memoryPage(t)
	path := savedNote(t, folder, memory.Note{Type: "Person", Title: "Anna", Body: "Likes night trains."})
	note, err := folder.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder.Root(), "big.md"), make([]byte, 1<<20+1), 0o600); err != nil {
		t.Fatal(err)
	}
	// While the note cannot be removed, the owner is told, and it is still there.
	file := filepath.Join(folder.Root(), path)
	if err := os.Chmod(filepath.Dir(file), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(file), 0o700) })
	remove := notePath(path) + "&revision=" + note.Revision
	if code := call("DELETE", remove, nil, nil); code != http.StatusServiceUnavailable {
		t.Errorf("delete in a folder that cannot be changed: %d", code)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if code := call("DELETE", remove, nil, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the note is still there: %v", err)
	}
}
