package apps

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Opt-in browser/native checks use real installed React and Playwright, not model credentials.
func TestAppsBrowser(t *testing.T) {
	if os.Getenv("RUN_APPS_BROWSER") != "1" {
		t.Skip("set RUN_APPS_BROWSER=1 after building clients and installing desktop test dependencies")
	}
	s, e := Open(filepath.Join(t.TempDir(), "apps.sqlite"), filepath.Join(filepath.Dir(filepath.Join(t.TempDir(), "apps.sqlite")), "projects"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	source, e := os.ReadFile("testdata/checklist.tsx")
	if e != nil {
		t.Fatal(e)
	}
	v, e := s.Create(context.Background(), "Travel checklist", "")
	if e != nil {
		t.Fatal(e)
	}
	v, e = publishTestReact(t, s, context.Background(), v.ID, string(source), "")
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	script, _ := filepath.Abs("../../desktop/scripts/apps-smoke.cjs")
	cmd := exec.CommandContext(t.Context(), "node", script)
	cmd.Env = append(os.Environ(), "APPS_BACKEND="+server.URL, "APPS_ID="+v.ID)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	e = cmd.Run()
	if e != nil {
		t.Fatalf("browser failed: %v", e)
	}
}

func TestAppsChatCacheBrowser(t *testing.T) {
	if os.Getenv("RUN_APPS_BROWSER") != "1" {
		t.Skip("opt-in real chat cache and browser test")
	}
	s, e := Open(filepath.Join(t.TempDir(), "apps.sqlite"), filepath.Join(filepath.Dir(filepath.Join(t.TempDir(), "apps.sqlite")), "projects"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	v, e := s.Create(t.Context(), "Travel checklist", "travel")
	if e != nil {
		t.Fatal(e)
	}
	src, e := os.ReadFile("testdata/checklist.tsx")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = publishTestReact(t, s, t.Context(), v.ID, string(src), ""); e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	script, _ := filepath.Abs("../../desktop/scripts/app-card-smoke.cjs")
	if os.Getenv("APPS_NATIVE_MOBILE") == "1" {
		script, _ = filepath.Abs("../../mobile/scripts/app-card-android-smoke.cjs")
	}
	cmd := exec.CommandContext(t.Context(), "node", script)
	cmd.Env = append(os.Environ(), "APPS_BACKEND="+server.URL, "APPS_ID="+v.ID)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if e = cmd.Run(); e != nil {
		t.Fatal(e)
	}
}
