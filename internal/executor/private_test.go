package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"kami/harness/assembly"
)

func TestShellEnvironmentLeavesOutTheHostsSecrets(t *testing.T) {
	for _, name := range hostSecrets {
		t.Setenv(name, "synthetic")
	}
	t.Setenv("KAMI_TEST_ORDINARY", "kept")
	environment := shellEnvironment()
	for _, name := range hostSecrets {
		if slices.Contains(environment, name+"=synthetic") {
			t.Errorf("a command gets %s", name)
		}
	}
	if !slices.Contains(environment, "KAMI_TEST_ORDINARY=kept") {
		t.Error("a command lacks an ordinary variable")
	}
}

// The file tools work in the Host's own process, so no sandbox stands before them.
func TestToolsCannotOpenPrivateData(t *testing.T) {
	root := t.TempDir()
	data := &privateData{folder: filepath.Join(root, ".dsh")}
	for _, folder := range []string{".dsh/skills/mine", ".dsh/attachments/v1", ".dsh/storages", "workspaces/mine"} {
		if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{".dsh/.credentials.yaml", ".dsh/storages/account.json", ".dsh/skills/mine/SKILL.md", ".dsh/attachments/v1/report.txt"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte("synthetic"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"workspaces/mine/link": ".dsh", ".dsh/skills/mine/link": ".dsh/storages"} {
		if err := os.Symlink(filepath.Join(root, target), filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	for path, allowed := range map[string]bool{
		".dsh/.credentials.yaml": false, ".dsh/storages/account.json": false, ".dsh/storages/new.json": false, ".dsh/agents/accounts/codex/a/auth.json": false,
		"workspaces/mine/link/.credentials.yaml": false, ".dsh/skills/mine/link/account.json": false, ".dsh/skills-other": false,
		".dsh/skills/mine/SKILL.md": true, ".dsh/skills/new/SKILL.md": true, ".dsh/AGENTS.md": true, ".dsh/attachments/v1/report.txt": true,
		"workspaces/mine/new.txt": true, "workspaces/mine/.dsh/skills/a.md": true, ".": true,
	} {
		path = filepath.Join(root, path)
		got, err := data.limit(path)
		if allowed && (err != nil || got != path) || !allowed && !errors.Is(err, errPrivate) {
			t.Errorf("%s: allowed %t, got %q %v", path, allowed, got, err)
		}
	}
}

// Instruction files are read in the Host's own process too.
func TestSessionsLimitTheirInstructionFiles(t *testing.T) {
	resources, err := Builder{BrowserRoot: t.TempDir()}.BuildNative(context.Background(),
		assembly.NativeRuntimeIdentity{UserID: "owner", SessionID: "instructions", Workspace: t.TempDir()}, "activation")
	if err != nil {
		t.Fatal(err)
	}
	defer resources.Close()
	if resources.InstructionLimit == nil {
		t.Fatal("instruction files have no limit")
	}
}
