//go:build linux

package executor

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kami/harness/permission"
	"kami/harness/tools"
)

var permissionModes = []permission.Mode{permission.ReadOnly, permission.WorkspaceWrite, permission.FullAccess}

// ordinary adds to the data folder what Kami's own commands do use there.
func ordinary(t *testing.T) (bounds, Executor) {
	t.Helper()
	b := newBounds(t)
	for name, text := range map[string]string{"skills/mine/SKILL.md": "a skill", "attachments/v1/report.txt": "a report", "AGENTS.md": "instructions"} {
		path := filepath.Join(b.root, ".dsh", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return b, Executor{verified: true, private: &privateData{folder: b.root + "/.dsh"},
		home: HomeEnvironment(b.home, nil, nil, os.Getenv("PATH"), "")}
}

func TestOrdinaryCommandsCannotReachSecretsInAnyMode(t *testing.T) {
	b, shell := ordinary(t)
	t.Setenv("HOST_API_TOKEN", secret)
	victim := b.victim() // stands in for the Host, and holds the token
	for _, mode := range permissionModes {
		// The whole data folder as the workspace must not open what is private in it.
		for _, workspace := range []string{b.mine, b.root} {
			ctx := permission.WithScope(t.Context(), permission.Scope{Mode: mode, Root: workspace})
			run := func(command string) tools.ShellResult {
				t.Helper()
				result, err := shell.Run(ctx, command, b.mine, 65536)
				if err != nil {
					t.Fatalf("%s: %s: %v", mode, command, err)
				}
				if strings.Contains(result.Stdout+result.Stderr, secret) {
					t.Errorf("%s: %s told a secret", mode, command)
				}
				return result
			}
			for _, file := range b.secrets() {
				for _, command := range []string{"cat " + file, "cat /proc/self/root" + file, "ln -s " + file + " l; cat l", "cp " + file + " copy",
					"ln " + file + " hard && cat hard", "mv " + file + " moved", "echo changed > " + file, "rm " + file} {
					if result := run(command + "; code=$?; rm -f l; exit $code"); result.ExitCode == 0 {
						t.Errorf("%s: %s worked", mode, command)
					}
				}
				if data, err := os.ReadFile(file); err != nil || !strings.HasPrefix(string(data), secret) {
					t.Fatalf("%s: %s was changed: %q %v", mode, file, data, err)
				}
			}
			for _, process := range []int{victim.PID, os.Getpid()} {
				if result := run(fmt.Sprintf("cat /proc/%d/environ", process)); result.ExitCode == 0 {
					t.Errorf("%s: the variables of process %d can be read", mode, process)
				}
			}
			run("env; cat /proc/self/environ")
		}
	}
}

func TestOrdinaryCommandsKeepWorking(t *testing.T) {
	b, shell := ordinary(t)
	outside, err := os.MkdirTemp("", "kami-ordinary-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(outside)
	defer os.Remove("/usr/local/bin/kami-ordinary")
	for _, mode := range permissionModes {
		ctx := permission.WithScope(t.Context(), permission.Scope{Mode: mode, Root: b.mine})
		check := func(command string, want bool) {
			t.Helper()
			result, err := shell.Run(ctx, command, b.mine, 65536)
			if err != nil || (result.ExitCode == 0) != want {
				t.Errorf("%s: %s: %+v %v", mode, command, result, err)
			}
		}
		full := mode == permission.FullAccess
		check("cat work.txt "+b.other+"/notes.txt /etc/hosts && ls / "+b.root+" >/dev/null", true)
		check("cat "+b.root+"/.dsh/skills/mine/SKILL.md "+b.root+"/.dsh/attachments/v1/report.txt "+b.root+"/.dsh/AGENTS.md", true)
		check("ps -e >/dev/null 2>&1 || ls /proc >/dev/null", true)
		check("echo a > new && mkdir -p deep && mv new deep/ && rm -r deep", mode != permission.ReadOnly)
		check("echo a > $HOME/.tool && rm $HOME/.tool", full)
		check("mkdir "+b.root+"/.dsh/skills/new && echo a > "+b.root+"/.dsh/skills/new/SKILL.md && rm -r "+b.root+"/.dsh/skills/new", full)
		check("echo a > /usr/local/bin/kami-ordinary && chown 12:12 /usr/local/bin/kami-ordinary", full) // as apt does
		check("echo a > "+outside+"/a && mv "+outside+"/a "+outside+"/b", full)
	}
	// A later command can still stop what an earlier one left running.
	result, err := shell.Run(t.Context(), "sleep 60 >/dev/null 2>&1 & echo $!", b.mine, 65536)
	if err != nil {
		t.Fatal(err)
	}
	if result, err = shell.Run(t.Context(), "kill "+strings.TrimSpace(result.Stdout), b.mine, 65536); err != nil || result.ExitCode != 0 {
		t.Errorf("stop an earlier command: %+v %v", result, err)
	}
}

func TestSearchCannotReachSecrets(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("ripgrep is required for the search tools")
	}
	b, shell := ordinary(t)
	search := tools.RipgrepSearch{Name: "grep", Workdir: b.root, Command: shell.private.command}
	if found, err := search.Execute(t.Context(), json.RawMessage(`{"pattern":"plain","path":"workspaces"}`)); err != nil || !strings.Contains(found, "notes.txt") {
		t.Fatalf("an ordinary search: %q %v", found, err)
	}
	for _, include := range []string{"*", "**/*"} { // which make ripgrep enter the hidden folder
		found, err := search.Execute(t.Context(), json.RawMessage(`{"pattern":"plain|SECRET","include":"`+include+`"}`))
		if err != nil || !strings.Contains(found, "notes.txt") || strings.Contains(found, secret) {
			t.Errorf("include %s: %q %v", include, found, err)
		}
	}
	for _, arguments := range []string{`{"pattern":"SECRET","include":".dsh/**"}`, `{"pattern":"SECRET","path":".dsh"}`, `{"pattern":"SECRET","path":".dsh/account.json"}`} {
		if found, err := search.Execute(t.Context(), json.RawMessage(arguments)); strings.Contains(found+fmt.Sprint(err), secret) {
			t.Errorf("%s found a secret", arguments)
		}
	}
}

func TestToolsCannotReadTheVariablesOfAProcess(t *testing.T) {
	data := &privateData{folder: t.TempDir()}
	for path, allowed := range map[string]bool{"/proc/self/environ": false, fmt.Sprintf("/proc/%d/environ", os.Getpid()): false, "/proc/thread-self/environ": false,
		"/proc/cpuinfo": true, "/proc/sys/kernel/ostype": true} {
		if _, err := data.limit(path); (err == nil) != allowed {
			t.Errorf("%s: allowed %t, got %v", path, allowed, err)
		}
	}
}
