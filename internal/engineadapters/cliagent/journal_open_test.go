package cliagent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

// The Host can stop between making a session's folder and its first journal row.
// Nobody received that session, and the others must still open.
func TestInterruptedCreateDoesNotPreventRestart(t *testing.T) {
	for name, content := range map[string]string{"no journal": "", "torn first row": `{"kind":"cre`} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			e, _ := testEngine(t, root)
			kept := newSession(t, e).Ref()
			if err := e.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(root, uuid.NewString())
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			if content != "" {
				if err := os.WriteFile(filepath.Join(folder, "journal.jsonl"), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			restarted, _ := testEngine(t, root)
			if _, err := restarted.Resume(t.Context(), kept); err != nil {
				t.Fatal(err)
			}
		})
	}
}
