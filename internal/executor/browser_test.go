package executor

import (
	"encoding/json"
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two processes can start the same Session, and a Host can be killed while it
// writes. Whoever comes second must find a whole owner file or none.
func TestBrowserDirectoryIsMadeOnlyOnce(t *testing.T) {
	root := t.TempDir()
	for range 200 {
		id, start := uuid.NewString(), make(chan struct{})
		failed := make(chan error, 8)
		for range cap(failed) {
			go func() {
				<-start
				_, err := browserEnvironment(root, id)
				failed <- err
			}()
		}
		close(start)
		for range cap(failed) {
			if err := <-failed; err != nil {
				t.Fatal(err)
			}
		}
	}
	id := uuid.NewString()
	environment, err := browserEnvironment(root, id)
	if err != nil {
		t.Fatal(err)
	}
	directory := strings.TrimPrefix(environment[0], "AGENT_BROWSER_SOCKET_DIR=")
	if left, err := os.ReadDir(directory); err != nil || len(left) != 1 {
		t.Fatalf("left in the directory: %v, %v", left, err)
	}
	if err := os.WriteFile(filepath.Join(directory, "owner.json"), []byte(`{"agentSessionId":"another"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := browserEnvironment(root, id); err == nil {
		t.Fatal("took over the directory of another Session")
	}
}

func TestBrowserDirectoriesAreStableAndIsolatedByAgent(t *testing.T) {
	a, b := uuid.NewString(), uuid.NewString()
	first, err := browserEnvironment(defaultBrowserRoot, a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := browserEnvironment(defaultBrowserRoot, b)
	if err != nil {
		t.Fatal(err)
	}
	root := func(env []string) string { return strings.TrimPrefix(env[0], "AGENT_BROWSER_SOCKET_DIR=") }
	t.Cleanup(func() { _ = os.RemoveAll(root(first)); _ = os.RemoveAll(root(second)) })
	again, err := browserEnvironment(defaultBrowserRoot, a)
	if err != nil || root(first) != root(again) || root(first) == root(second) {
		t.Fatal(first, second, again, err)
	}
	// Upstream allows 64-character names; Linux sockaddr_un must fit the result.
	if len(filepath.Join(root(first), strings.Repeat("a", 64)+".sock")) >= 108 {
		t.Fatal("socket directory is too long")
	}
	raw, err := os.ReadFile(filepath.Join(root(first), "owner.json"))
	if err != nil {
		t.Fatal(err)
	}
	var owner struct {
		ID string `json:"agentSessionId"`
	}
	if json.Unmarshal(raw, &owner) != nil || owner.ID != a {
		t.Fatal(string(raw))
	}
}
