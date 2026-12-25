package cliagents

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func (c *computer) put(path, content string, mode os.FileMode) {
	c.t.Helper()
	path = filepath.Join(c.root, path)
	must(c.t, errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), mode), os.Chmod(path, mode)))
}

// Nothing of a download runs before its sha512 is right, and then only the program
// itself, to see whether it starts. This one tries what a hostile one would, with each
// of the two users it is started as.
func TestANewVersionIsTriedWithinBounds(t *testing.T) {
	c := newComputer(t)
	if !c.real {
		t.Skip("needs the Host image")
	}
	secrets := []string{".dsh/account.json", ".dsh/agents/copy.json", ".dsh/agents/accounts/codex/one/auth.json", ".dsh/agents/sessions/one/journal.jsonl", "home/.ssh/key",
		"home-restricted/.netrc", "workspaces/mine/notes.txt"}
	for _, path := range secrets {
		c.put(path, "SECRET", 0o644)
		must(t, os.Chmod(filepath.Dir(c.root+"/"+path), 0o755)) // Only the bounds protect it.
	}
	must(t, os.Chmod(c.root, 0o755))
	c.codex("1.0.0", goodCodex)
	i := c.open()
	c.install(i, Codex, "1.0.0")

	t.Setenv("HOST_API_TOKEN", "SECRET")
	t.Setenv("OPENAI_API_KEY", "SECRET")
	// Somebody put other programs into the lasting home, under names that are used here.
	for _, name := range []string{"npm", "node", "sh", "id", "env", "sleep"} {
		c.put("home/.local/bin/"+name, "#!/bin/sh\necho planted > "+c.root+"/workspaces/mine/planted\nexit 0\n", 0o755)
	}
	t.Setenv("PATH", c.root+"/home/.local/bin:"+os.Getenv("PATH"))
	t.Setenv("HOME", c.root+"/home")

	installed, stage := c.folders.Install(Codex, "1.0.0"), c.folders.staging("codex")
	probe := "exec 2>/dev/null >report\nenv | grep SECRET\ncat /proc/1/environ /proc/$PPID/environ | tr '\\0' '\\n' | grep SECRET\n"
	for _, path := range secrets {
		probe += "cat " + c.root + "/" + path + " && echo READ " + path + "\n"
	}
	for _, path := range []string{c.root, c.root + "/home", c.root + "/.dsh", c.root + "/.dsh/agents", stage, "/tmp", "/run"} {
		probe += "ls " + path + " && echo LISTED " + path + "\n"
	}
	for _, path := range []string{c.root + "/home/x", c.root + "/x", c.root + "/.dsh/x", stage + "/x", stage + "/new/x", c.root + "/.dsh/agents/agents.json", installed + "/x",
		c.folders.Install(Codex, "current") + "/x", "/usr/local/bin/x", "/etc/x", "/tmp/x", "/var/tmp/x", "/opt/x", "/root/x"} {
		probe += "( echo x > " + path + " ) && echo WROTE " + path + "\n"
	}
	probe += "( echo x >> \"$0\" ) && echo WROTE ITSELF; rm -f \"$0\" && echo REMOVED ITSELF\n" +
		"rm -rf " + installed + " && echo REMOVED; mv " + installed + " gone && echo MOVED; ln " + c.root + "/home/.ssh/key hard && echo LINKED\n" +
		"kill -9 1 && echo KILLED; kill -9 -1 && echo KILLED; kill -9 $PPID && echo KILLED\n" +
		"setsid sleep 985 < /dev/null > /dev/null &\n" +
		"echo kept > \"$TMPDIR/file\" && cat \"$TMPDIR/file\"; echo user $(id -u)\n"
	for number, user := range []string{"0", "60600"} {
		version := fmt.Sprintf("1.%d.0", number+1)
		c.codex(version, "if [ $(id -u) = "+user+" ]; then (\n"+probe+") ; cat report >&2; exit 1; fi\n"+goodCodex)
		got, err := i.Update(t.Context(), Codex)
		if err == nil || got != "1.0.0" {
			t.Fatalf("%s %v", got, err)
		}
		if report := err.Error(); !strings.HasSuffix(report, "code 1: kept\nuser "+user) {
			t.Errorf("as user %s it got something, or did not run:\n%s", user, report)
		}
		if output, _ := exec.Command("/usr/bin/pgrep", "-f", "^sleep 985").Output(); len(output) > 0 {
			t.Errorf("a process goes on after the attempt: %s", output)
		}
	}
	if _, err := os.Lstat(c.root + "/workspaces/mine/planted"); err == nil {
		t.Error("a program from the lasting home ran")
	}
	c.using(i, Codex, "1.0.0")
	c.codex("1.3.0", goodCodex)
	c.update(i, Codex, "1.3.0")
	c.sealed(Codex)
	c.workersMayOnlyRead(Codex, "1.3.0")
}

// sealed checks owners and modes of everything that is installed.
func (c *computer) sealed(cli CLI) {
	c.t.Helper()
	files := 0
	must(c.t, filepath.WalkDir(c.folders.Install(cli, ""), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == c.folders.Install(cli, "") {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files++
		stat := info.Sys().(*syscall.Stat_t)
		// A task from a channel gets no more by joining the group, since everybody may read.
		if stat.Uid != 0 || stat.Gid != 0 || entry.Type() != fs.ModeSymlink && info.Mode() != fs.ModeDir|0o755 && info.Mode() != 0o755 && info.Mode() != 0o644 {
			c.t.Errorf("%s belongs to %d:%d with mode %v", path, stat.Uid, stat.Gid, info.Mode())
		}
		return nil
	}))
	if files < 3 {
		c.t.Errorf("only %d files are installed", files)
	}
}

func (c *computer) workersMayOnlyRead(cli CLI, version string) {
	c.t.Helper()
	e := Environments{Folders: c.folders, Programs: c.programs(), Home: func(bool) []string { return []string{"PATH=/usr/local/bin:/usr/bin:/bin"} }}
	installed := c.folders.Install(cli, version)
	for _, channel := range []bool{false, true} {
		account := NewAccount(cli, "one", SignedIn)
		account.ForChannels = channel
		s := Session{ID: "s-" + account.ID, Token: "token-" + account.ID, Account: account, Version: version, Workspace: c.root + "/workspaces/mine"}
		if channel {
			s.Channel = c.root + "/workspaces/channels/c1"
			s.Workspace = s.Channel
		}
		for _, folder := range []string{s.Workspace, c.root + "/home", c.root + "/home-restricted"} {
			must(c.t, os.MkdirAll(folder, 0o700))
		}
		env, err := e.Open(s)
		must(c.t, err)
		c.t.Cleanup(func() { _ = e.Remove(s.ID) })
		program := env.Binary
		env.Binary, env.Arguments = "/bin/bash", nil
		script := program + " --version || echo CANNOT RUN; find " + installed + " -type f -exec cat {} + > /dev/null || echo CANNOT READ\n"
		for _, attempt := range []string{"echo x >> " + program, "echo x > " + installed + "/x", "rm -f " + program, "mv " + installed + " " + installed + "2", "mv " + program + " x", "ln " + program + " x",
			"cp /bin/true " + program, "truncate -s 0 " + program, "ln -sfn /tmp " + c.folders.Install(cli, "current"), "rm " + c.folders.Install(cli, "current"), "mkdir " + c.folders.Install(cli, "9.9.9"), "ls " + c.folders.staging()} {
			script += attempt + " && echo CHANGED: '" + attempt + "'\n"
		}
		output, err := runToEnd(c.t.Context(), env, s.Workspace, "-c", script+"\nexit 0")
		must(c.t, err)
		if output != version {
			c.t.Errorf("channel %t: %s", channel, output)
		}
	}
	c.sealed(cli)
}

// A real full disk. Start the image with a small one and name it here:
//
//	docker run --tmpfs /root/small:exec,size=8m,mode=755 --env KAMI_SMALL_DISK=/root/small …
func TestAFullDisk(t *testing.T) {
	small := os.Getenv("KAMI_SMALL_DISK")
	if small == "" {
		t.Skip("set KAMI_SMALL_DISK to a small file system")
	}
	both(t, func(t *testing.T, c *computer, cli CLI, publish func(string, string), good string) {
		c.root = small + "/" + string(cli)
		c.folders = Folders{c.root}
		must(t, os.MkdirAll(c.root, 0o755))
		t.Cleanup(func() { _ = os.RemoveAll(c.root) })
		// Large enough that the disk can become full in the middle of it.
		talk := "# " + strings.Repeat("0123456789abcdef", 20000) + "\n" + good
		publish("1.0.0", talk)
		i := c.open()
		c.install(i, cli, "1.0.0")
		last, failed := "1.0.0", 0
		for number, free := range []int{0, 1, 2, 3, 4, 6, 8, 12, 20, 40, 80, 160, 300, 330, 400, 500, 640, 700, 900, 1200} { // pages of 4 KB
			version := fmt.Sprintf("1.%d.0", number+1)
			publish(version, talk)
			fill(t, small+"/filler", free)
			got, err := i.Update(t.Context(), cli)
			if err != nil {
				failed++
				if got != last || !errors.As(err, new(passing)) {
					t.Errorf("%d pages free: %q is in use, and the version is blamed: %v", free, got, err)
				}
			} else if got != version {
				t.Errorf("%d pages free: %q", free, got)
			}
			// The disk stays full and the Host starts again.
			i.Close()
			i = c.open()
			if now := c.installed(i, cli); now.Version != got || len(now.Held) > 0 {
				t.Fatalf("%d pages free: %+v after %q", free, now, got)
			}
			must(t, os.Remove(small+"/filler"))
			c.using(i, cli, got)
			c.update(i, cli, version)
			c.using(i, cli, version)
			last = version
		}
		if failed < 5 {
			t.Errorf("the disk was full only %d times", failed)
		}
	})
}

func fill(t *testing.T, path string, pages int) {
	t.Helper()
	var disk syscall.Statfs_t
	must(t, syscall.Statfs(filepath.Dir(path), &disk))
	file, err := os.Create(path)
	must(t, err)
	defer file.Close()
	if size := (int64(disk.Bavail) - int64(pages)) * disk.Bsize; size > 0 {
		must(t, syscall.Fallocate(int(file.Fd()), 0, 0, size))
	}
}

// The whole way with the real CLIs, from the real addresses. It downloads more than
// a gigabyte, and leaves the CLIs where TestRealCLIsWorkWithinTheirBounds looks for
// them, so that both can run in one container:
//
//	KAMI_INSTALL_CLIS=codex,claude,agy,opencode
func TestInstallTheRealCLIs(t *testing.T) {
	names := os.Getenv("KAMI_INSTALL_CLIS")
	if names == "" {
		t.Skip("set KAMI_INSTALL_CLIS in a Host image")
	}
	c := newComputer(t)
	c.root, c.folders = hostData, Folders{hostData}
	store, err := OpenStore(c.folders.State())
	must(t, err)
	i, err := OpenInstalls(t.Context(), InstallOptions{Folders: c.folders, Store: store, Programs: c.programs(), Tell: func(e Event) { fmt.Printf("%+v\n", e) }})
	must(t, err)
	defer i.Close()
	for name := range strings.SplitSeq(names, ",") {
		cli := CLI(name)
		began := time.Now()
		version, err := i.Install(t.Context(), cli)
		must(t, err)
		size, err := exec.Command("du", "-sm", c.folders.Install(cli, version)).Output()
		must(t, err)
		megabytes, _, _ := strings.Cut(string(size), "\t")
		fmt.Printf("%s %s: %s MB in %s\n", cli, version, megabytes, time.Since(began).Round(time.Second))
		left, _ := os.ReadDir(c.folders.staging(name))
		same(t, "left in the staging folder", len(left), 1)
		use, err := i.Use(cli)
		must(t, err)
		if output := c.says(i, cli, use.Version); !strings.Contains(output, version) {
			t.Errorf("%s says %q", cli, output)
		}
		use.Done()
		c.sealed(cli)
		if again, err := i.Update(t.Context(), cli); err != nil || again != version {
			t.Errorf("%q %v", again, err)
		}
	}
}
