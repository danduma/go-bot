//go:build linux

package executor

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func (b bounds) write(path, content string, mode os.FileMode) {
	b.t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), mode), os.Chmod(path, mode)); err != nil {
		b.t.Fatal(err)
	}
}

func (b bounds) shell(script string) {
	b.t.Helper()
	if output, err := exec.Command("/bin/bash", "-c", script).CombinedOutput(); err != nil {
		b.t.Fatalf("%s: %v: %s", script, err, output)
	}
}

func TestAChannelsProgramHasNoRights(t *testing.T) {
	b := newBounds(t)
	access := b.channel()
	access.Groups = []int{20001, 30002}
	program, err := confinedProgram(access, nil, "/bin/cat", "/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	output, err := program.output()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Uid:\t60600\t60600\t60600\t60600\n", "Gid:\t60600\t60600\t60600\t60600\n", "Groups:\t20001 30002 \n",
		"CapInh:\t0000000000000000\n", "CapPrm:\t0000000000000000\n", "CapEff:\t0000000000000000\n", "CapAmb:\t0000000000000000\n", "NoNewPrivs:\t1\n"} {
		if !strings.Contains(output, want) {
			t.Errorf("status lacks %q:\n%s", want, output)
		}
	}
	b.refused(access, "chown 0 work.txt", "chgrp 0 work.txt", "setpriv --clear-groups true", "mkdir /usr/local/planted")
}

func TestAChannelsFoldersBelongToItsUser(t *testing.T) {
	b := newBounds(t)
	access := b.channel()
	// As the Host leaves them, with modes that let only root in.
	b.write(b.mine+"/deep/er/file.txt", "before", 0o600)
	b.write(b.restricted+"/.config/tool", "before", 0o600)
	b.write(b.installs+"/tool/run", "#!/bin/sh\necho runs", 0o700)
	b.write(b.home+"/key", secret, 0o600)
	work := "echo after > deep/er/file.txt && chmod 640 deep/er/file.txt && touch -d 2020-01-01 deep/er/file.txt && echo after > $HOME/.config/tool && " + b.installs + "/tool/run"
	b.allowed(access, work)
	// The Host writes there while no task runs, and the next one can use it.
	b.write(b.mine+"/later/file.txt", "before", 0o600)
	b.allowed(access, "echo after > later/file.txt && rm -r later deep && test $(stat -c %u $HOME) = 60600")

	for path, want := range map[string]string{
		b.home: "0 0 700", b.home + "/key": "0 0 600", b.other: "0 0 700", b.other + "/notes.txt": "0 0 600",
		b.root + "/.dsh/account.json": "0 0 700", b.foreign: "0 0 700", b.installs + "/tool/run": "0 60600 750", b.root + "/.dsh": "0 60600 710",
	} {
		output, err := exec.Command("stat", "-c", "%u %g %a", path).Output()
		if got := strings.TrimSpace(string(output)); err != nil || got != want {
			t.Errorf("%s is %s, want %s (%v)", path, got, want, err)
		}
	}
	// The owner still works everywhere, also where the channel does.
	owner := b.owner()
	owner.Write = append(owner.Write, b.restricted)
	b.allowed(owner, "echo owner > new && echo owner > work.txt && echo owner >> $HOME/key && echo owner > "+b.restricted+"/.config/tool && rm new")
}

// A link or a second name in a channel's folder can lead to a file outside it.
func TestHandingOverLeavesTheOutsideAlone(t *testing.T) {
	b := newBounds(t)
	outside := []string{b.other + "/notes.txt", b.other + "/linked.txt", b.other, "/usr/local"}
	b.write(outside[1], "plain", 0o600)
	b.shell("cd " + b.mine + " && ln -s " + outside[0] + " link && ln -s " + b.other + " folder && ln " + outside[1] + " second && ln -s /usr/local system")
	before := detailsOf(t, outside)
	b.allowed(b.channel(), "test $(stat -c %u link) = 60600 && rm link folder system")
	looking := b.channel()
	looking.Look, looking.Write = looking.Write, nil
	b.allowed(looking, "cat work.txt")
	if after := detailsOf(t, outside); !slices.Equal(before, after) {
		t.Errorf("before %+v, after %+v", before, after)
	}
}

// A running task exchanges names as fast as it can while folders are handed over.
func TestHandingOverCannotBeTricked(t *testing.T) {
	b := newBounds(t)
	access := b.channel()
	target := b.other + "/notes.txt"
	outside := []string{target, b.other}
	before := detailsOf(t, outside)
	b.allowed(access, "mkdir -p swap/real && echo a > swap/real/notes.txt && ln -s "+b.other+" swap/link && cp -r swap/real swap/spare")
	program, err := confinedProgram(access, []string{"PATH=" + os.Getenv("PATH")}, "/usr/bin/python3", "-c", `
import os
os.chdir("swap")
while True:
    for a, b in (("real", "entry"), ("entry", "real"), ("link", "entry"), ("entry", "link")):
        try: os.rename(a, b)
        except OSError: pass
`)
	if err != nil {
		t.Fatal(err)
	}
	program.Dir = b.mine
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = program.Process.Kill(); _ = program.Wait() }()
	for range 400 {
		b.shell("cd " + b.mine + "/swap && chown -h 0:0 . spare spare/notes.txt")
		if err := access.handOver(); err != nil && !errors.Is(err, unix.ENOENT) {
			t.Fatal(err)
		}
		if after := detailsOf(t, outside); !slices.Equal(before, after) {
			t.Fatalf("before %+v, after %+v", before, after)
		}
	}
}

func TestAChannelReachesOnlyTheSocketMeantForIt(t *testing.T) {
	b := newBounds(t)
	folder := filepath.Join(b.root, ".dsh", privateSocket)
	paths := []string{folder + "/kami.sock", b.root + "/.dsh/private.sock", b.root + "/.dsh/agents.sock"}
	listen := func(path string) net.Listener {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		listener, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			_ = listener.Close()
			t.Fatal(err)
		}
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()
		return listener
	}
	listener := listen(paths[0])
	t.Cleanup(func() { _ = listener.Close() })
	for _, path := range paths[1:] {
		private := listen(path)
		t.Cleanup(func() { _ = private.Close() })
	}
	before := detailsOf(t, paths[1:])
	access := b.channel()
	access.Connect = []string{folder}
	dial := "python3 -c 'import socket,sys; socket.socket(socket.AF_UNIX).connect(sys.argv[1])' "
	b.allowed(access, dial+paths[0])
	// The grant is to the directory, so rebinding the Host socket keeps working.
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	listener = listen(paths[0])
	b.allowed(access, dial+paths[0])
	for _, path := range paths[1:] {
		b.refused(access, dial+path)
	}
	b.refused(access, "ls "+folder, "touch "+folder+"/extra", "rm "+paths[0])
	if after := detailsOf(t, paths[1:]); !slices.Equal(before, after) {
		t.Fatalf("unrelated sockets changed: before %+v, after %+v", before, after)
	}
}

func TestFilesForARunningProgram(t *testing.T) {
	for _, owner := range []bool{true, false} {
		b := newBounds(t)
		tools := b.root + "/.dsh/agents/sessions/mine/tools"
		access := b.channel()
		if owner {
			access = b.owner()
		}
		if err := os.MkdirAll(tools, 0o700); err != nil {
			t.Fatal(err)
		}
		access.Read = append(access.Read, tools)
		b.allowed(access, "ln -s "+b.other+"/notes.txt "+b.session+"/image.png")
		if err := errors.Join(access.WriteFile(b.session, "image.png", []byte("image")), access.WriteFile(tools, "mcp.json", []byte("settings"))); err != nil {
			t.Fatal(err)
		}
		if !owner {
			// Without another start, which would hand them over.
			for path, want := range map[string]details{b.session + "/image.png": {Mode: 0o100600, UID: SharedUser, GID: SharedUser}, tools + "/mcp.json": {Mode: 0o100640, GID: SharedUser}} {
				got := detailsOf(t, []string{path})[0]
				got.Changed = unix.Timespec{}
				if got != want {
					t.Errorf("%s: %+v, want %+v", path, got, want)
				}
			}
		}
		b.allowed(access, "test $(cat "+b.session+"/image.png) = image && test $(cat "+tools+"/mcp.json) = settings && echo a > "+b.session+"/image.png")
		b.refused(access, "echo a > "+tools+"/mcp.json")
		if data, err := os.ReadFile(b.other + "/notes.txt"); err != nil || string(data) != "plain" {
			t.Fatalf("a link was followed: %s %v", data, err)
		}
		for _, name := range []string{"../x", "a/b", "..", "."} {
			if err := access.WriteFile(b.session, name, nil); err == nil {
				t.Errorf("%s was written", name)
			}
		}
		if err := access.WriteFile(b.other, "x", nil); err == nil {
			t.Error("a file was written in another folder")
		}
	}
}

// Git refuses repositories of another user, because their settings can name
// programs to run.
func TestGitAcrossUsers(t *testing.T) {
	b := newBounds(t)
	b.shell("cd " + b.mine + " && git init -q . && git -c user.name=a -c user.email=a@b commit -q --allow-empty -m one")
	looking := b.channel()
	looking.Look, looking.Write = looking.Write, nil
	b.allowed(looking, "git log --oneline")
	b.allowed(b.channel(), "git status && echo a > file && git add file && git -c user.name=a -c user.email=a@b commit -q -m two",
		"GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=user.name GIT_CONFIG_VALUE_0=kept sh -c 'test \"$(git config user.name)\" = kept'")
	b.refused(b.owner(), "git status")

	environment := trustFolders([]string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=kept"})
	command := exec.Command("git", "config", "--get-regexp", ".*")
	command.Env, command.Dir = append(environment, "PATH="+os.Getenv("PATH")), "/"
	if output, err := command.Output(); err != nil || string(output) != "user.name kept\nsafe.directory *\n" {
		t.Errorf("%s %v", output, err)
	}
}

// tar, cp and install want to set owners when root runs them.
func TestTheOwnersInstallersKeepWorking(t *testing.T) {
	b := newBounds(t)
	b.shell("cd " + b.other + " && mkdir -p package && echo '{\"name\":\"parcel\",\"version\":\"1.0.0\"}' > package/package.json && " +
		"python3 -c 'import os; os.setxattr(\"package/package.json\", \"user.a\", b\"b\")' && tar c --owner=12345 --group=12345 -zf parcel.tgz package")
	archive := b.other + "/parcel.tgz"
	b.allowed(b.owner(), "tar xzf "+archive+" && test $(stat -c %u package) = 0", "cp -a /etc/hosts copied && install -o 12 -m 755 /etc/hosts installed && test -x installed",
		"cp -a "+b.other+"/package kept", "npm install --no-audit --no-fund "+archive+" && test -f node_modules/parcel/package.json")
	b.refused(b.owner(), "python3 -c 'import os; os.setxattr(\"work.txt\", \"user.a\", b\"b\")'")
	b.shell("cp " + archive + " " + b.mine)
	b.allowed(b.channel(), "tar xzf parcel.tgz && test $(stat -c %u package) = 60600", "cp -a /etc/hosts copied")
}
