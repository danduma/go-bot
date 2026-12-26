package host

import (
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"kami/internal/apps"
	"kami/internal/cliagents/driver"
)

// checkedAppTool is the `app` tool of a Host that checks builds in a real Chromium.
func checkedAppTool(t *testing.T, root string, check appCheck) (appTool, *apps.Store) {
	t.Helper()
	store, err := apps.Open(filepath.Join(root, ".dsh", "apps", "apps.sqlite"), filepath.Join(root, "workspaces", "apps"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	check.private = filepath.Join(root, ".dsh")
	store.Look = check.look
	return appTool{store: store}, store
}

func publishWithTool(t *testing.T, tool appTool, app apps.App, page string) (string, error) {
	t.Helper()
	dist := filepath.Join(app.ProjectPath, "dist")
	if err := errors.Join(os.MkdirAll(dist, 0o700), os.WriteFile(filepath.Join(dist, "index.html"), []byte(page), 0o600)); err != nil {
		t.Fatal(err)
	}
	return tool.Execute(t.Context(), json.RawMessage(`{"operation":"publish","id":"`+app.ID+`","sourcePath":"dist"}`))
}

// brokenChangeStaysOut publishes a working app and then a broken change to it.
func brokenChangeStaysOut(t *testing.T, tool appTool, store *apps.Store) {
	t.Helper()
	app, err := store.Create(t.Context(), "Trips", "travel")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publishWithTool(t, tool, app, "<h1>Trips</h1>"); err != nil {
		t.Fatal(err)
	}
	live, err := store.Get(t.Context(), app.ID)
	if err != nil || !live.Published {
		t.Fatal(live, err)
	}
	_, err = publishWithTool(t, tool, app, "<h1>Trips</h1><script>groupByDay()</script>")
	if err == nil || !strings.Contains(err.Error(), "groupByDay is not defined") || !strings.Contains(err.Error(), "still live") {
		t.Fatalf("the worker was told: %v", err)
	}
	pictures := regexp.MustCompile(`/\S+\.png`).FindAllString(err.Error(), -1)
	if len(pictures) != 2 {
		t.Fatalf("pictures: %v in %v", pictures, err)
	}
	for _, path := range pictures {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = png.Decode(file)
		_ = file.Close()
		if err != nil || !strings.HasPrefix(path, app.ProjectPath) {
			t.Fatal(path, err)
		}
	}
	if now, err := store.Get(t.Context(), app.ID); err != nil || now.Build != live.Build {
		t.Fatal(now, err)
	}
}

func TestAWorkerHearsWhyItsBuildWasRefused(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("needs Node")
	}
	browsers := []string{hostBrowser(), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"}
	at := slices.IndexFunc(browsers, func(path string) bool { _, err := os.Stat(path); return err == nil })
	if at < 0 {
		t.Skip("needs Chromium; name it in AGENT_BROWSER_EXECUTABLE_PATH")
	}
	t.Setenv("HOST_API_TOKEN", "synthetic-secret")
	sdk, _ := filepath.Abs("../../build/apps/sdk")
	programs := &openPrograms{}
	root := t.TempDir()
	tool, store := checkedAppTool(t, root, appCheck{node: node, sdk: sdk, browser: browsers[at], programs: programs})
	brokenChangeStaysOut(t, tool, store)
	for _, access := range programs.access {
		if access.Owner || len(access.Own) != 1 || len(access.Write)+len(access.Read)+len(access.Look)+len(access.Connect) != 0 ||
			!slices.Equal(access.Hidden, []string{filepath.Join(root, ".dsh")}) || len(access.Groups) == 0 {
			t.Errorf("the browser runs with %+v", access)
		}
		if _, err := os.Stat(access.Own[0]); err == nil {
			t.Error("the browser's folder is still there")
		}
	}
	if len(programs.access) != 2 {
		t.Errorf("%d checks", len(programs.access))
	}
}

func TestAMissingBrowserIsNotTheAppsFault(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("needs Node")
	}
	sdk, _ := filepath.Abs("../../build/apps/sdk")
	var programs driver.Programs = &openPrograms{}
	tool, store := checkedAppTool(t, t.TempDir(), appCheck{node: node, sdk: sdk, browser: "/nowhere/chromium", programs: programs})
	app, err := store.Create(t.Context(), "Trips", "travel")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publishWithTool(t, tool, app, "<h1>Trips</h1>"); !errors.Is(err, apps.ErrNotChecked) || !strings.Contains(err.Error(), "/nowhere/chromium") {
		t.Fatal(err)
	}
	if now, err := store.Get(t.Context(), app.ID); err != nil || now.Published {
		t.Fatal(now, err)
	}
}
