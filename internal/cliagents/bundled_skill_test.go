package cliagents

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"kami/internal/cli"
)

func TestBundledKamiSkillAppearsInEveryCLI(t *testing.T) {
	var want bytes.Buffer
	if err := cli.Run(context.Background(), []string{"skills", "get", "kami"}, nil, &want, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for _, spec := range Specs() {
		t.Run(string(spec.ID), func(t *testing.T) {
			e, root := environments(t)
			s := ownerSession(root, NewAccount(spec.ID, "one", SignedIn))
			env := open(t, e, s)
			folder := env.Private
			if spec.OwnHome {
				folder = env.Variable("HOME")
			}
			path := filepath.Join(folder, spec.Skills, "kami", "SKILL.md")
			data, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(data, want.Bytes()) {
				t.Fatalf("discovered skill at %s = %q, %v; want bundled kami skill", path, data, err)
			}
			custom := []byte("owner's edited Kami skill")
			if err := os.WriteFile(path, custom, 0o600); err != nil {
				t.Fatal(err)
			}
			open(t, e, s)
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, custom) {
				t.Fatalf("reopening replaced custom skill: %q, %v", got, err)
			}
		})
	}
}

func TestBundledKamiSkillLeavesExistingDefinitionsAlone(t *testing.T) {
	for _, name := range []string{"kami/SKILL.md", "custom.md", "personal/SKILL.md", "kami/notes.txt"} {
		t.Run(name, func(t *testing.T) {
			e, root := environments(t)
			path := filepath.Join(e.Folders.Skills(), name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			custom := []byte("---\nname: kami\ndescription: Owner's Kami tools\n---\nCustom instructions.\n")
			if err := os.WriteFile(path, custom, 0o600); err != nil {
				t.Fatal(err)
			}
			open(t, e, ownerSession(root, NewAccount(Claude, "one", SignedIn)))
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, custom) {
				t.Fatalf("changed existing skill: %q, %v", got, err)
			}
			if name != "kami/SKILL.md" {
				if _, err := os.Lstat(filepath.Join(e.Folders.Skills(), "kami", "SKILL.md")); !os.IsNotExist(err) {
					t.Fatalf("installed a bundle over an existing definition: %v", err)
				}
			}
		})
	}
}
