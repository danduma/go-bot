package integration

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"kami/internal/apps"
)

// Reopen an unmodified snapshot of the production Host's actual data and HTML.
// Client interactions run on a disposable copy and never require a model call.
func TestAppSavedClient(t *testing.T) {
	directory, script := os.Getenv("APP_SAVED_EVAL_DIR"), os.Getenv("APP_SAVED_EVAL_SCRIPT")
	if directory == "" || script == "" {
		t.Skip("opt-in client checks for a real generated App")
	}
	var run struct{ AppID, Spec string }
	b, err := os.ReadFile(filepath.Join(directory, "run.json"))
	if err != nil || json.Unmarshal(b, &run) != nil || run.AppID == "" {
		t.Fatal("read real generation manifest", err)
	}
	b, err = os.ReadFile(filepath.Join(directory, "host-apps.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(t.TempDir(), "apps.sqlite")
	if err := os.WriteFile(database, b, 0600); err != nil {
		t.Fatal(err)
	}
	appSource := filepath.Join(directory, "host-apps")
	if output, err := exec.CommandContext(t.Context(), "cp", "-R", appSource, filepath.Join(filepath.Dir(database), "apps")).CombinedOutput(); err != nil {
		t.Fatalf("copy saved application: %v %s", err, output)
	}
	store, err := apps.Open(database, filepath.Join(filepath.Dir(database), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.Application(t.Context(), run.AppID); err != nil {
		t.Fatal("saved current app unavailable", err)
	}
	server := httptest.NewServer(store.Handler())
	defer server.Close()
	output := filepath.Join(directory, "client-verified")
	if err := os.MkdirAll(output, 0700); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), "node", script)
	cmd.Env = append(os.Environ(), "APPS_BACKEND="+server.URL, "APPS_ID="+run.AppID, "APP_DESIGN_EVAL_SPEC="+run.Spec, "APP_DESIGN_EVAL_OUTPUT="+output)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal("saved production App client checks", err)
	}
}
