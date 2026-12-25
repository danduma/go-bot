package cliagents

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/executor"
)

// A command can leave its process group, forget its environment and lose its
// parents, and must still end with its session, whichever user it runs as.
func TestNothingOutlivesItsSession(t *testing.T) {
	builder, err := executor.NewVerifiedBuilder("container")
	if err != nil {
		t.Skip("needs the Host image: " + err.Error())
	}
	for name, channel := range map[string]bool{"owner": false, "channel": true} {
		t.Run(name, func(t *testing.T) {
			root, err := os.MkdirTemp("/root", "kami-stop-")
			must(t, err)
			t.Cleanup(func() { _ = os.RemoveAll(root) })
			e := Environments{Folders: Folders{root}, Programs: builder, Home: func(bool) []string { return []string{"PATH=" + os.Getenv("PATH")} }}
			for _, folder := range []string{"/home", "/home-restricted", "/workspaces/channels/c1", "/workspaces/mine"} {
				must(t, os.MkdirAll(root+folder, 0o700))
			}
			account := NewAccount(Codex, "one", SignedIn)
			account.ForChannels = channel
			program, err := specs[0].Program(e.Folders.Install(Codex, "1.0.0"), runtime.GOARCH)
			must(t, err)
			must(t, os.MkdirAll(filepath.Dir(program), 0o755))
			must(t, exec.Command("cp", "/bin/bash", program).Run())

			start := func(id string) *driver.Process {
				t.Helper()
				s := Session{ID: id, Token: "token-" + id, Account: account, Version: "1.0.0", Workspace: root + "/workspaces/mine"}
				if channel {
					s.Channel = root + "/workspaces/channels/c1"
					s.Workspace = s.Channel
				}
				env, err := e.Open(s)
				must(t, err)
				t.Cleanup(func() { _ = e.Remove(id) })
				env.Arguments = nil
				p, err := driver.Start(env, s.Workspace, "-c", "env -i setsid sh -c 'sleep 987 & sleep 986 & wait' >/dev/null 2>&1 </dev/null & disown; echo started; sleep 0.3; echo ready; read end")
				must(t, err)
				until(t, p, "ready")
				return p
			}
			sleeping := func() int {
				output, _ := exec.Command("pgrep", "-c", "-f", "^sleep 98[67]").Output()
				count, err := strconv.Atoi(strings.TrimSpace(string(output)))
				must(t, err)
				return count
			}
			first, second := start("s1"), start("s2")
			if count := sleeping(); count != 4 {
				t.Fatalf("%d commands run", count)
			}
			// The CLI ends first, so its commands are nobody's children.
			must(t, first.CloseInput())
			<-first.Exited()
			time.Sleep(100 * time.Millisecond)
			if err := first.Stop(nil); err != nil {
				t.Error(err)
			}
			if count := sleeping(); count != 2 {
				t.Errorf("%d commands run, want those of the other session", count)
			}
			if err := second.Stop(nil); err != nil {
				t.Error(err)
			}
			if count := sleeping(); count != 0 {
				t.Errorf("%d commands outlived their session", count)
			}
		})
	}
}
