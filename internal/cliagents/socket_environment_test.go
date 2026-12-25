package cliagents

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"kami/internal/cliagents/driver"
	"kami/internal/kamitools"
)

func TestWorkerSocketMatchesNarrowGrant(t *testing.T) {
	folders := Folders{Root: "/root/harness"}
	want := "/root/harness/.dsh/agents/socket/kami.sock"
	if got := folders.ToolSocket(); got != want {
		t.Fatalf("Host socket = %q, want %q", got, want)
	}
	for name, got := range map[string]string{"driver": driver.KamiSocket, "transport": kamitools.DefaultSocket} {
		if got != want {
			t.Fatalf("%s socket = %q, grant requires %q", name, got, want)
		}
	}
	for _, spec := range Specs() {
		for _, shared := range []bool{false, true} {
			if shared && spec.Terminals {
				continue // Terminal-based CLIs cannot run channel tasks.
			}
			name := string(spec.ID) + map[bool]string{false: "/owner", true: "/channel"}[shared]
			t.Run(name, func(t *testing.T) {
				e, root := environments(t)
				s := ownerSession(root, NewAccount(spec.ID, "one", SignedIn))
				if shared {
					s.Account.ForChannels = true
					s.Channel = filepath.Join(root, "workspaces", "channels", "c1")
					s.Workspace = filepath.Join(s.Channel, "job")
				}
				env := open(t, e, s)
				grant := filepath.Join(root, ".dsh", "agents", "socket")
				if !slices.Equal(env.Access.Connect, []string{grant}) {
					t.Fatalf("socket grant = %v, want only %s", env.Access.Connect, grant)
				}
				if filepath.Dir(e.Folders.ToolSocket()) != env.Access.Connect[0] {
					t.Fatal("Host socket lies outside the connection grant")
				}
				for _, paths := range [][]string{env.Access.Own, env.Access.Read, env.Access.Write, env.Access.Look} {
					for _, path := range paths {
						rel, err := filepath.Rel(path, e.Folders.ToolSocket())
						if err == nil && filepath.IsLocal(rel) {
							t.Fatalf("socket also covered by file access to %s", path)
						}
					}
				}
				info, err := os.Stat(e.Folders.Socket())
				if err != nil || !info.IsDir() {
					t.Fatalf("socket directory: %v, %v", info, err)
				}
			})
		}
	}
}
