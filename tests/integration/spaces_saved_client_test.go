package integration

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"kami/internal/spaces"
)

// Reopen an unmodified snapshot of the production Host's actual data and HTML.
// Client interactions run on a disposable copy and never require a model call.
func TestSpaceSavedClient(t *testing.T) {
	directory, script := os.Getenv("SPACE_SAVED_EVAL_DIR"), os.Getenv("SPACE_SAVED_EVAL_SCRIPT")
	if directory == "" || script == "" {
		t.Skip("opt-in client checks for a real generated Space")
	}
	var run struct{ SpaceID, Spec string }
	b, err := os.ReadFile(filepath.Join(directory, "run.json"))
	if err != nil || json.Unmarshal(b, &run) != nil || run.SpaceID == "" {
		t.Fatal("read real generation manifest", err)
	}
	b, err = os.ReadFile(filepath.Join(directory, "host-spaces.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(t.TempDir(), "spaces.sqlite")
	if err := os.WriteFile(database, b, 0600); err != nil {
		t.Fatal(err)
	}
	appSource := filepath.Join(directory, "host-apps")
	if output, err := exec.CommandContext(t.Context(), "cp", "-R", appSource, filepath.Join(filepath.Dir(database), "apps")).CombinedOutput(); err != nil {
		t.Fatalf("copy saved application: %v %s", err, output)
	}
	store, err := spaces.Open(database, filepath.Join(filepath.Dir(database), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.Application(t.Context(), run.SpaceID); err != nil {
		t.Fatal("saved current app unavailable", err)
	}
	server := httptest.NewServer(store.Handler())
	defer server.Close()
	output := filepath.Join(directory, "client-verified")
	if err := os.MkdirAll(output, 0700); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), "node", script)
	cmd.Env = append(os.Environ(), "SPACES_BACKEND="+server.URL, "SPACES_ID="+run.SpaceID, "SPACE_DESIGN_EVAL_SPEC="+run.Spec, "SPACE_DESIGN_EVAL_OUTPUT="+output)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal("saved production Space client checks", err)
	}
}
