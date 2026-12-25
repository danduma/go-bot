package host

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"kami/internal/cliagents"
	"kami/internal/testsupport/clifixture"
)

// Without accounts nothing is downloaded, and a damaged list of them is a problem for
// the agents and not for the Host.
func TestTheHostStartsAndStopsWithoutAgents(t *testing.T) {
	for name, content := range map[string]string{"no list": "", "a damaged list": "{\"accounts\":", "an empty list": "{}"} {
		root := t.TempDir()
		state := cliagents.Folders{Root: root}.State()
		if content != "" {
			if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(state, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		stop := keepAgentsCurrent(t.Context(), root, clifixture.Unconfined{})
		began := time.Now()
		stop()
		if waited := time.Since(began); waited > 5*time.Second {
			t.Errorf("%s: stopping took %s", name, waited)
		}
		if kept, err := os.ReadFile(state); content != "" && (err != nil || string(kept) != content) {
			t.Errorf("%s: became %q %v", name, kept, err)
		}
		if entries, _ := os.ReadDir(cliagents.Folders{Root: root}.Installs()); len(entries) > 0 {
			t.Errorf("%s: %v were installed", name, entries)
		}
	}
}
