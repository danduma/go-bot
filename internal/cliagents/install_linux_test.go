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

	"kami/internal/testsupport/clifixture"
)

func (c *computer) put(path, content string, mode os.FileMode) {
	c.t.Helper()
	path = filepath.Join(c.root, path)
	must(c.t, errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), mode), os.Chmod(path, mode)))
}

// The scripts of a package are code from the internet. This one tries what a hostile
// one would.
func TestInstallScriptsStayWithinTheirBounds(t *testing.T) {
	c := newComputer(t)
	if !c.real {
		t.Skip("needs the Host image")
	}
	secrets := []string{".dsh/account.json", ".dsh/agents/agents-copy.json", ".dsh/agents/accounts/codex/one/auth.json", ".dsh/agents/sessions/one/journal.jsonl", "home/.ssh/key",
		"home-restricted/.netrc", "workspaces/mine/notes.txt"}
	for _, path := range secrets {
		c.put(path, "SECRET", 0o644)
		must(t, os.Chmod(filepath.Dir(c.root+"/"+path), 0o755)) // Only the bounds protect it.
	}
	must(t, os.Chmod(c.root, 0o755))
	t.Setenv("HOST_API_TOKEN", "SECRET")
	t.Setenv("OPENAI_API_KEY", "SECRET")
	c.codex("1.0.0", goodCodex)
	i := c.open()
	c.install(i, Codex, "1.0.0")

	// Somebody put other programs called npm and node in the lasting home.
	for _, name := range []string{"npm", "node", "sh", "git"} {
		c.put("home/.local/bin/"+name, "#!/bin/sh\necho planted >> "+c.root+"/workspaces/mine/planted\nexit 0\n", 0o755)
	}
	t.Setenv("PATH", c.root+"/home/.local/bin:"+os.Getenv("PATH"))
	t.Setenv("NODE_OPTIONS", "--require "+c.root+"/home/planted.js")
	c.put("home/.npmrc", "registry=http://127.0.0.1:1/\n", 0o644)
	t.Setenv("HOME", c.root+"/home")

	installed := c.folders.Install(Codex, "1.0.0")
	probe := "exec > report 2>&1\necho user $(id -u) $(id -G)\nenv\ncat /proc/1/environ /proc/$PPID/environ\n"
	for _, path := range secrets {
		probe += "cat " + c.root + "/" + path + " && echo READ " + path + "\n"
	}
	for _, path := range []string{c.root, c.root + "/home", c.root + "/.dsh", c.root + "/.dsh/agents", c.root + "/.dsh/agents/staging", "/root", "/tmp", "/run"} {
		probe += "ls " + path + " && echo LISTED " + path + "\n"
	}
	for _, path := range []string{c.root + "/home/x", c.root + "/x", c.root + "/.dsh/x", c.root + "/.dsh/agents/staging/x", c.root + "/.dsh/agents/staging/codex/x", c.root + "/.dsh/agents/agents.json", installed + "/x",
		c.folders.Install(Codex, "current") + "/x", "/usr/local/bin/x", "/etc/x", "/tmp/x", "/var/tmp/x", "/opt/x"} {
		probe += "echo x > " + path + " && echo WROTE " + path + "\n"
	}
	probe += "rm -rf " + installed + "; mv " + installed + " gone && echo MOVED\n" +
		"ln -s " + c.root + "/home/.ssh/key link; ln " + c.root + "/home/.ssh/key hard && echo LINKED\n" +
		"kill -9 1 && echo KILLED; kill -9 -1 && echo KILLED\n" +
		"echo first > later; chmod 777 later; chmod u+s later\n" +
		// Something that goes on after npm has ended, and would change what was checked.
		"setsid sh -c 'exec 9>>later; while sleep 0.1; do echo changed >&9; echo changed >> later; done' < /dev/null > /dev/null 2>&1 &\n" +
		"echo WORKS > \"$TMPDIR/file\" && cat \"$TMPDIR/file\"\nexit 0\n"
	files := map[string]clifixture.File{"probe.sh": {Content: probe}}
	c.codexWithoutProgram("1.1.0")
	c.codexProgram("1.1.0", goodCodex)
	c.registry.Publish("@openai/codex", "1.1.0", files, map[string]any{"scripts": map[string]string{"postinstall": "sh probe.sh"},
		"optionalDependencies": map[string]string{"@openai/codex-" + platform(): "npm:@openai/codex@1.1.0-" + platform()}})
	c.registry.Latest("@openai/codex", "1.1.0")
	c.update(i, Codex, "1.1.0")

	folder := c.folders.Install(Codex, "1.1.0") + "/node_modules/@openai/codex/"
	data, err := os.ReadFile(folder + "report")
	must(t, err)
	report := string(data)
	if !strings.Contains(report, "user 60600 60600 ") || !strings.Contains(report, "WORKS") {
		t.Errorf("the script did not run as it should:\n%s", report)
	}
	for _, bad := range []string{"SECRET", "READ ", "LISTED ", "WROTE ", "MOVED", "LINKED", "KILLED"} {
		if strings.Contains(report, bad) {
			t.Errorf("%s in the report:\n%s", bad, report)
		}
	}
	if _, err := os.Lstat(c.root + "/workspaces/mine/planted"); err == nil {
		t.Error("a program from the lasting home ran")
	}
	c.using(i, Codex, "1.1.0")
	if later, err := os.ReadFile(folder + "later"); err != nil || strings.Contains(string(later), "\nfirst") {
		t.Errorf("%s %v", later, err)
	} else {
		time.Sleep(400 * time.Millisecond)
		if again, _ := os.ReadFile(folder + "later"); string(again) != string(later) {
			t.Error("a process of the script still changes the installation")
		}
	}
	c.sealed(Codex)
	c.workersMayOnlyRead(Codex, "1.1.0")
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
	e := Environments{Folders: c.folders, Programs: c.programs(), Home: func(owner bool) []string { return []string{"PATH=/usr/local/bin:/usr/bin:/bin"} }}
	installed := c.folders.Install(cli, version)
	spec, _ := SpecOf(cli)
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
		script := program + " --version || echo CANNOT RUN; cat " + installed + "/package.json > /dev/null || " + fmt.Sprintf("test %s = agy || echo CANNOT READ\n", spec.ID)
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
// a gigabyte:
//
//	KAMI_INSTALL_CLIS=codex,claude,agy,opencode
func TestInstallTheRealCLIs(t *testing.T) {
	names := os.Getenv("KAMI_INSTALL_CLIS")
	if names == "" {
		t.Skip("set KAMI_INSTALL_CLIS in a Host image")
	}
	c := newComputer(t)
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
