package host

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTitlesAreReadAgainOnlyAfterTheJournalChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.v4.jsonl")
	if err := os.WriteFile(path, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var cache journalCache[string]
	reads := 0
	read := func(title string, fail error) (string, error) {
		return cache.read(path, func() (string, error) { reads++; return title, fail })
	}
	if _, err := read("", errors.New("busy")); err == nil {
		t.Fatal("a failed read was cached")
	}
	for range 3 {
		if title, err := read("First", nil); err != nil || title != "First" {
			t.Fatal(title, err)
		}
	}
	if reads != 2 {
		t.Fatalf("unchanged journal was read %d times", reads-1)
	}
	if err := os.WriteFile(path, []byte("one\nrenamed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if title, _ := read("Second", nil); title != "Second" {
		t.Fatalf("stale title %q", title)
	}
}
