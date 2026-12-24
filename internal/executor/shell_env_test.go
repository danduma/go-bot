package executor

import (
	"slices"
	"strings"
	"testing"
)

func TestShellEnvironmentInheritsContainerEnvironment(t *testing.T) {
	t.Setenv("HOME", "/root")
	t.Setenv("NPM_CONFIG_PREFIX", "/root/.local")
	t.Setenv("GOPATH", "/root/go")
	t.Setenv("GOCACHE", "/root/.cache/go-build")
	t.Setenv("SERVERAGENT_OSS_ACCESS_KEY_ID", "oss-key-visible-to-shell")
	t.Setenv("SERVERAGENT_OSS_ACCESS_KEY_SECRET", "oss-secret-visible-to-shell")
	values := shellEnvironment()
	joined := "\n" + strings.Join(values, "\n") + "\n"
	for _, want := range []string{
		"HOME=/root", "NPM_CONFIG_PREFIX=/root/.local",
		"GOPATH=/root/go", "GOCACHE=/root/.cache/go-build",
		"SERVERAGENT_OSS_ACCESS_KEY_ID=oss-key-visible-to-shell", "SERVERAGENT_OSS_ACCESS_KEY_SECRET=oss-secret-visible-to-shell",
	} {
		if !strings.Contains(joined, "\n"+want+"\n") {
			t.Fatalf("missing inherited shell environment %q in %q", want, joined)
		}
	}
}

func TestHomeEnvironmentPutsTheHomeBeforeTheImage(t *testing.T) {
	got := HomeEnvironment("/data/home", []string{"/data/home/.local/venv/bin"}, []string{"/data/agents/bin"}, "/usr/local/bin:/usr/bin", "/usr/local/lib/node_modules")
	want := []string{
		"HOME=/data/home",
		"PATH=/data/home/.local/venv/bin:/data/home/.local/bin:/data/agents/bin:/usr/local/bin:/usr/bin",
		"NPM_CONFIG_PREFIX=/data/home/.local",
		"NODE_PATH=/data/home/.local/lib/node_modules:/usr/local/lib/node_modules",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("home environment = %q, want %q", got, want)
	}
	// An empty entry would make the shell search the current folder.
	if got := HomeEnvironment("/data/home", nil, nil, "/usr/bin", "")[3]; got != "NODE_PATH=/data/home/.local/lib/node_modules" {
		t.Fatal(got)
	}
}
