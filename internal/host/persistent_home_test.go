package host

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/enginebridge"
	"kami/harness/tools"
	"kami/internal/channels"
	"kami/internal/credentials"
	"kami/internal/sessionmeta"
)

// testImagePython builds what the image holds: an environment with pip and one
// package of its own.
func testImagePython(t *testing.T) string {
	t.Helper()
	image := filepath.Join(t.TempDir(), "agent-venv")
	if output, err := exec.Command("python3", "-m", "venv", image).CombinedOutput(); err != nil {
		t.Fatalf("create the image's Python: %v\n%s", err, output)
	}
	if err := os.WriteFile(filepath.Join(pythonSite(t, image), "image_package.py"), []byte("origin = 'image'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return image
}

func pythonSite(t *testing.T, venv string) string {
	t.Helper()
	sites, err := filepath.Glob(filepath.Join(venv, "lib", "python*", "site-packages"))
	if err != nil || len(sites) != 1 {
		t.Fatal("expected one site-packages folder", sites, err)
	}
	return sites[0]
}

func writeWheel(t *testing.T, directory, name, version string) {
	t.Helper()
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(directory, name+"-"+version+"-py3-none-any.whl"))
	if err != nil {
		t.Fatal(err)
	}
	archive, info := zip.NewWriter(file), name+"-"+version+".dist-info/"
	for path, content := range map[string]string{
		name + ".py":              "version = '" + version + "'\ndef main(): print('" + name + "', version)\n",
		info + "METADATA":         "Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\n",
		info + "WHEEL":            "Wheel-Version: 1.0\nGenerator: test\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
		info + "entry_points.txt": "[console_scripts]\n" + name + " = " + name + ":main\n",
		info + "RECORD":           "",
	} {
		entry, err := archive.Create(path)
		if err == nil {
			_, err = entry.Write([]byte(content))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}
}

// useWheels makes pip in a home install from a local folder.
func useWheels(t *testing.T, home, wheels string) {
	t.Helper()
	directory := filepath.Join(home, ".config", "pip")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "pip.conf"), []byte("[global]\nno-index = true\nfind-links = "+wheels+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// shell runs a command the way a session's shell does.
func shell(t *testing.T, environment []string, script string) string {
	t.Helper()
	command := exec.Command("/bin/sh", "-ec", script)
	command.Env = append(os.Environ(), environment...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, output)
	}
	return strings.TrimSpace(string(output))
}

func openTestHomes(t *testing.T, root, image string) *persistentHomes {
	t.Helper()
	homes := openPersistentHomes(t.Context(), root, image)
	if problems := slices.Concat(homes.owner.problems, homes.restricted.problems); len(problems) > 0 {
		t.Fatal(problems)
	}
	return homes
}

func TestPersistentHome(t *testing.T) {
	image := testImagePython(t) // takes seconds, and no test changes it
	for name, test := range map[string]func(*testing.T, string){
		"pip packages stay beside the image's":                    testPipPackagesStayBesideTheImages,
		"an unfinished Python environment is repaired":            testUnfinishedPythonEnvironmentIsRepaired,
		"the restricted home shares nothing with the owner's":     testRestrictedHomeSharesNothingWithTheOwners,
		"a new Python version installs earlier packages again":    testNewPythonVersionInstallsEarlierPackagesAgain,
		"an interrupted Python restore continues at the next one": testInterruptedPythonRestoreContinuesAtTheNextStart,
		"an unfinished restore outlives another new version":      testUnfinishedPythonRestoreOutlivesAnotherVersion,
		"a damaged home does not stop the Host":                   testDamagedHomeDoesNotStopTheHost,
		"a home that cannot be repaired does not stop the Host":   testHomeThatCannotBeRepairedDoesNotStopTheHost,
		"the Host runs the image's programs":                      testHostRunsTheImagesPrograms,
	} {
		t.Run(name, func(t *testing.T) { test(t, image) })
	}
}

func testPipPackagesStayBesideTheImages(t *testing.T, image string) {
	root, wheels := t.TempDir(), t.TempDir()
	writeWheel(t, wheels, "added_tool", "1.0")
	homes := openTestHomes(t, root, image)
	useWheels(t, homes.owner.directory, wheels)

	own := homes.environment(true)
	shell(t, own, "pip install --quiet added-tool")
	if got := shell(t, own, "added_tool"); got != "added_tool 1.0" {
		t.Fatal(got)
	}
	if installed := filepath.Join(pythonSite(t, homes.owner.python), "added_tool.py"); !strings.HasPrefix(installed, homes.owner.directory) {
		t.Fatal(installed)
	} else if _, err := os.Stat(installed); err != nil {
		t.Fatal(err)
	}
	if got := shell(t, own, "python -c 'import image_package, added_tool; print(image_package.origin)'"); got != "image" {
		t.Fatal(got)
	}

	// The same home under a second container with the same image.
	again := openTestHomes(t, root, image)
	if got := shell(t, again.environment(true), "added_tool"); got != "added_tool 1.0" {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(again.owner.python, pythonSource)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an unchanged Python asks for a restore", err)
	}
}

func testUnfinishedPythonEnvironmentIsRepaired(t *testing.T, image string) {
	root := t.TempDir()
	homes := openTestHomes(t, root, image)
	for _, path := range []string{filepath.Join(pythonSite(t, homes.owner.python), pythonLink), filepath.Join(homes.owner.python, "bin", "python3"), filepath.Join(homes.owner.python, "bin", "pip")} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	homes = openTestHomes(t, root, image)
	shell(t, homes.environment(true), "pip --version; python -c 'import image_package'")
}

func testRestrictedHomeSharesNothingWithTheOwners(t *testing.T, image string) {
	root := t.TempDir()
	// The Host itself runs with the owner's home, and shells inherit from it.
	for _, name := range []string{"HOME", "NPM_CONFIG_PREFIX", "NODE_PATH"} {
		t.Setenv(name, os.Getenv(name))
	}
	t.Setenv("PATH", filepath.Join(root, "home", ".local", "bin")+":"+os.Getenv("PATH"))
	homes := openTestHomes(t, root, image)
	if err := homes.adopt(); err != nil {
		t.Fatal(err)
	}
	if got := shell(t, nil, "echo $HOME"); got != filepath.Join(root, "home") {
		t.Fatal(got)
	}
	restricted := shell(t, homes.environment(false), "env")
	if !strings.Contains(restricted, "HOME="+filepath.Join(root, "home-restricted")) {
		t.Fatal(restricted)
	}
	for _, private := range []string{filepath.Join(root, "home") + "/", filepath.Join(root, ".dsh")} {
		if strings.Contains(restricted, private) {
			t.Errorf("a restricted shell is told about %s:\n%s", private, restricted)
		}
	}
	own := shell(t, homes.environment(true), "echo $PATH")
	want := []string{filepath.Join(homes.owner.python, "bin"), filepath.Join(root, "home", ".local", "bin"), filepath.Join(root, ".dsh", "agents", "bin")}
	if got := filepath.SplitList(own)[:3]; !slices.Equal(got, want) {
		t.Fatalf("PATH starts with %q, want %q", got, want)
	}
}

func testNewPythonVersionInstallsEarlierPackagesAgain(t *testing.T, image string) {
	previous := restoreDelays
	restoreDelays = []time.Duration{300 * time.Millisecond, 300 * time.Millisecond, 300 * time.Millisecond, 300 * time.Millisecond}
	t.Cleanup(func() { restoreDelays = previous })
	root, old, wheels := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "wheels")
	writeWheel(t, old, "kept_tool", "1.0")
	writeWheel(t, old, "raised_tool", "1.0")

	homes := openTestHomes(t, root, image)
	useWheels(t, homes.owner.directory, old)
	shell(t, homes.environment(true), "pip install --quiet kept-tool raised-tool")
	agePython(t, homes, "3.2")

	// Nothing can be downloaded at first, as in a container without a network.
	useWheels(t, homes.owner.directory, wheels)
	homes = openTestHomes(t, root, image)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); homes.restore(ctx) }()
	wait := func(what string, ready func() bool) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Minute); !ready(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s; notice: %q", what, homes.notice(true))
			}
		}
	}
	wait("the failure is not reported", func() bool { return strings.Contains(homes.notice(true), "last attempt failed") })
	if notice := homes.notice(true); !strings.Contains(notice, "kept-tool, raised-tool") {
		t.Fatal(notice)
	}
	if notice := homes.notice(false); notice != "" {
		t.Fatal("the owner's packages are named in a shared chat:", notice)
	}
	second := make(chan struct{})
	go func() { defer close(second); homes.restore(ctx) }()
	select {
	case <-second:
	case <-time.After(5 * time.Second):
		t.Fatal("a second restore ran beside the first")
	}

	// One package has no build of its old version for the new Python.
	writeWheel(t, wheels, "raised_tool", "2.0")
	writeWheel(t, wheels, "kept_tool", "1.0")
	writeWheel(t, wheels, "kept_tool", "3.0")
	wait("the packages were not installed", func() bool {
		_, err := os.Stat(filepath.Join(homes.owner.python, pythonSource))
		return errors.Is(err, os.ErrNotExist)
	})
	<-done
	if got := shell(t, homes.environment(true), "kept_tool; raised_tool"); got != "kept_tool 1.0\nraised_tool 2.0" {
		t.Fatal(got)
	}
	if notice := homes.notice(true); notice != "" {
		t.Fatal(notice)
	}
}

func testInterruptedPythonRestoreContinuesAtTheNextStart(t *testing.T, image string) {
	root, wheels := t.TempDir(), t.TempDir()
	writeWheel(t, wheels, "kept_tool", "1.0")
	homes := openTestHomes(t, root, image)
	useWheels(t, homes.owner.directory, wheels)
	shell(t, homes.environment(true), "pip install --quiet kept-tool")
	agePython(t, homes, "3.2")
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	openTestHomes(t, root, image).restore(stopped)

	homes = openTestHomes(t, root, image)
	if status, err := homes.restorePython(t.Context(), homes.owner); err != nil {
		t.Fatal(status, err)
	}
	if got := shell(t, homes.environment(true), "kept_tool"); got != "kept_tool 1.0" {
		t.Fatal(got)
	}
}

// agePython leaves what remains of an older Python once the image has a newer
// one: its packages are there, its interpreter is gone.
func agePython(t *testing.T, homes *persistentHomes, version string) {
	t.Helper()
	aged := filepath.Join(filepath.Dir(homes.owner.python), "venv-"+version)
	if err := os.Rename(homes.owner.python, aged); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Rename(filepath.Dir(pythonSite(t, aged)), filepath.Join(aged, "lib", "python"+version)), os.RemoveAll(filepath.Join(aged, "bin"))); err != nil {
		t.Fatal(err)
	}
}

func testUnfinishedPythonRestoreOutlivesAnotherVersion(t *testing.T, image string) {
	root, wheels := t.TempDir(), t.TempDir()
	for _, name := range []string{"first_tool", "second_tool", "third_tool"} {
		writeWheel(t, wheels, name, "1.0")
	}
	homes := openTestHomes(t, root, image)
	useWheels(t, homes.owner.directory, wheels)
	shell(t, homes.environment(true), "pip install --quiet first-tool")
	// Two updates bring a new Python each, and nothing could be restored between.
	agePython(t, homes, "3.2")
	homes = openTestHomes(t, root, image)
	shell(t, homes.environment(true), "pip install --quiet second-tool")
	agePython(t, homes, "3.3")
	homes = openTestHomes(t, root, image)
	shell(t, homes.environment(true), "pip install --quiet third-tool")
	agePython(t, homes, "3.10")

	homes = openTestHomes(t, root, image)
	if status, err := homes.restorePython(t.Context(), homes.owner); err != nil {
		t.Fatal(status, err)
	}
	if got := shell(t, homes.environment(true), "first_tool; second_tool; third_tool"); got != "first_tool 1.0\nsecond_tool 1.0\nthird_tool 1.0" {
		t.Fatal(got)
	}
	if sources, err := homes.owner.pendingSources(homes.owner.python); err != nil || len(sources) != 0 {
		t.Fatal("the finished restore is still pending", sources, err)
	}
}

// Agents, and people in a channel that may use the computer, can put anything in
// a home. Each case damages one, keeps a file that must not be lost, and says
// what Kami must be told about.
func testDamagedHomeDoesNotStopTheHost(t *testing.T, image string) {
	write := func(path string) error { return os.WriteFile(path, []byte("precious"), 0o600) }
	replace := func(path string, with func(string) error) error {
		return errors.Join(os.RemoveAll(path), with(path))
	}
	dangling := func(path string) error { return os.Symlink("/opt/of-the-old-container", path) }
	pipe := func(path string) error { return syscall.Mkfifo(path, 0o600) }
	folder := func(path string) error {
		return errors.Join(os.MkdirAll(path, 0o700), write(filepath.Join(path, "file")))
	}
	type damage struct {
		told   string // the entry that is set aside
		python bool   // told is the Python environment
		do     func(home, venv string) error
	}
	both := map[string]damage{
		"home is a file":            {told: "", do: func(home, _ string) error { return replace(home, write) }},
		"home is a lost link":       {told: "", do: func(home, _ string) error { return replace(home, dangling) }},
		".local is a file":          {told: ".local", do: func(home, _ string) error { return replace(filepath.Join(home, ".local"), write) }},
		".local is a pipe":          {told: ".local", do: func(home, _ string) error { return replace(filepath.Join(home, ".local"), pipe) }},
		".local/bin is a lost link": {told: ".local/bin", do: func(home, _ string) error { return replace(filepath.Join(home, ".local", "bin"), dangling) }},
		".local links out of the home": {told: ".local", do: func(home, _ string) error {
			return replace(filepath.Join(home, ".local"), func(path string) error { return os.Symlink(filepath.Dir(image), path) })
		}},
		"Python's packages link out of the home": {python: true, do: func(_, venv string) error {
			return replace(filepath.Join(venv, "lib"), func(path string) error { return os.Symlink(filepath.Join(image, "lib"), path) })
		}},
		"Python folder is a file": {python: true, do: func(_, venv string) error { return replace(venv, write) }},
		"Python folder links itself": {python: true, do: func(_, venv string) error {
			return replace(venv, func(path string) error { return os.Symlink(path, path) })
		}},
		"Python's bin is a file": {python: true, do: func(_, venv string) error { return replace(filepath.Join(venv, "bin"), write) }},
		"Python is a folder":     {python: true, do: func(_, venv string) error { return replace(filepath.Join(venv, "bin", "python3"), folder) }},
		"Python is garbage": {python: true, do: func(_, venv string) error {
			link, _ := filepath.Glob(filepath.Join(venv, "lib", "python*", "site-packages", pythonLink))
			return errors.Join(os.Remove(link[0]), replace(filepath.Join(venv, "bin", "python3"), func(path string) error {
				return os.WriteFile(path, []byte("#!/bin/sh\nexit 7\n"), 0o700)
			}))
		}},
	}
	owners := map[string]damage{
		".packages is a file":      {told: ".packages", do: func(home, _ string) error { return replace(filepath.Join(home, ".packages"), write) }},
		"package list is a pipe":   {told: packageList, do: func(home, _ string) error { return replace(filepath.Join(home, packageList), pipe) }},
		"package list is a folder": {told: packageList, do: func(home, _ string) error { return replace(filepath.Join(home, packageList), folder) }},
		"package list links out of the home": {told: packageList, do: func(home, _ string) error {
			outside := filepath.Join(filepath.Dir(home), "private.txt")
			return errors.Join(write(outside), replace(filepath.Join(home, packageList), func(path string) error { return os.Symlink(outside, path) }))
		}},
		"package list is a lost link": {told: packageList, do: func(home, _ string) error { return replace(filepath.Join(home, packageList), dangling) }},
	}
	restricted := map[string]damage{
		".local links to the owner's": {told: ".local", do: func(home, _ string) error {
			return replace(filepath.Join(home, ".local"), func(path string) error {
				return os.Symlink(filepath.Join(filepath.Dir(home), ownerHome, ".local"), path)
			})
		}},
	}
	run := func(name string, owner bool, d damage) {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			homes := openTestHomes(t, root, image)
			home := homes.restricted
			if owner {
				home = homes.owner
			}
			if err := d.do(home.directory, home.python); err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(home.directory, d.told)
			if d.python {
				want = home.python
			}
			damaged, err := os.Lstat(want)
			if err != nil {
				t.Fatal(err)
			}

			opened := make(chan *persistentHomes, 1)
			go func() { opened <- openPersistentHomes(t.Context(), root, image) }()
			select {
			case homes = <-opened:
			case <-time.After(3 * time.Minute):
				t.Fatal("the Host waits for ever")
			}
			shell(t, homes.environment(owner), "pip --version; python -c 'import image_package'; test -d ~/.local/bin; touch ~/.local/bin/new")
			if notice := homes.notice(owner); !strings.Contains(notice, want+" was damaged") {
				t.Fatalf("Kami is not told about %s: %q", want, notice)
			}
			if notice := homes.notice(!owner); notice != "" {
				t.Fatal("the other home is blamed:", notice)
			}
			kept, err := filepath.Glob(want + ".set-aside-*")
			if err != nil || len(kept) != 1 {
				t.Fatal("what was there is gone", kept, err)
			}
			if now, err := os.Lstat(kept[0]); err != nil || !os.SameFile(damaged, now) {
				t.Fatal("something else was set aside", err)
			}
			if info, err := os.Stat(filepath.Join(root, ownerHome, filepath.Dir(packageList))); err != nil || !info.IsDir() {
				t.Fatal("apt has nowhere to keep its list", err)
			}
			// The repair lasts.
			openTestHomes(t, root, image)
		})
	}
	for name, d := range both {
		run("owner: "+name, true, d)
		run("restricted: "+name, false, d)
	}
	for name, d := range owners {
		run("owner: "+name, true, d)
	}
	for name, d := range restricted {
		run("restricted: "+name, false, d)
	}

	t.Run("packages of a damaged Python are installed again", func(t *testing.T) {
		root, wheels := t.TempDir(), t.TempDir()
		writeWheel(t, wheels, "kept_tool", "1.0")
		homes := openTestHomes(t, root, image)
		useWheels(t, homes.owner.directory, wheels)
		shell(t, homes.environment(true), "pip install --quiet kept-tool")
		if err := replace(filepath.Join(homes.owner.python, "bin"), write); err != nil {
			t.Fatal(err)
		}
		homes = openPersistentHomes(t.Context(), root, image)
		if status, err := homes.restorePython(t.Context(), homes.owner); err != nil {
			t.Fatal(status, err)
		}
		if got := shell(t, homes.environment(true), "kept_tool"); got != "kept_tool 1.0" {
			t.Fatal(got)
		}
	})
	t.Run("a pipe in place of the restore marker", func(t *testing.T) {
		root := t.TempDir()
		homes := openTestHomes(t, root, image)
		if err := pipe(filepath.Join(homes.restricted.python, pythonSource)); err != nil {
			t.Fatal(err)
		}
		homes = openTestHomes(t, root, image)
		done := make(chan error, 1)
		go func() { _, err := homes.restorePython(t.Context(), homes.restricted); done <- err }()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("the unreadable marker was ignored")
			}
		case <-time.After(time.Minute):
			t.Fatal("the restore waits for ever")
		}
	})
}

func testHomeThatCannotBeRepairedDoesNotStopTheHost(t *testing.T, image string) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ownerHome), []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
	if os.WriteFile(filepath.Join(root, "probe"), nil, 0o600) == nil {
		t.Skip("this user can write everywhere")
	}
	homes := openPersistentHomes(t.Context(), root, image)
	for _, owner := range []bool{true, false} {
		if got := shell(t, homes.environment(owner), "echo works"); got != "works" {
			t.Fatal(got)
		}
		if notice := homes.notice(owner); !strings.Contains(notice, "Python packages you install now are lost") {
			t.Fatal(notice)
		}
	}
	// Nothing can be restored either; the attempts must neither crash nor wait.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	homes.restore(ctx)
}

func testHostRunsTheImagesPrograms(t *testing.T, image string) {
	root := t.TempDir()
	t.Setenv("HOME", os.Getenv("HOME"))
	t.Setenv("PATH", filepath.Join(root, "home", ".local", "bin")+":"+os.Getenv("PATH"))
	homes := openTestHomes(t, root, image)
	for _, name := range []string{"rg", "ffprobe", "ffmpeg", "pdftotext"} {
		if err := os.WriteFile(filepath.Join(root, "home", ".local", "bin", name), []byte("#!/bin/sh\necho \"the owner's\"\nexit 9\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := homes.adopt(); err != nil {
		t.Fatal(err)
	}
	if got := shell(t, homes.environment(true), "rg || true"); got != "the owner's" {
		t.Fatal("the owner's shell does not run the owner's program:", got)
	}
	workdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workdir, "report.txt"), []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := tools.RipgrepSearch{Name: "glob", Workdir: workdir}.Execute(t.Context(), json.RawMessage(`{"pattern":"*.txt"}`))
	if err != nil || !strings.Contains(found, "report.txt") {
		t.Fatal(found, err)
	}
	for _, name := range []string{"ffprobe", "ffmpeg", "pdftotext"} {
		if path, _ := exec.LookPath(name); strings.HasPrefix(path, root) {
			t.Errorf("the Host would run %s", path)
		}
	}
}

// The Host reads and writes in a home as root, so no link there may lead it out.
func TestFilesOfAHomeAreNotReachedThroughLinks(t *testing.T) {
	root := t.TempDir()
	h := hostHome{directory: filepath.Join(root, "home")}
	outside := filepath.Join(root, "outside")
	for _, folder := range []string{h.directory + "/real", outside} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	in := func(name string) string { return filepath.Join(h.directory, name) }
	if err := errors.Join(os.WriteFile(outside+"/secret", []byte("secret"), 0o600), os.Symlink(outside+"/secret", in("file")), os.Symlink(outside, in("folder")),
		os.Symlink("../outside", in("relative")), os.Symlink("real", in("inside")), syscall.Mkfifo(in("pipe"), 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"file", "folder/secret", "relative/secret", "../outside/secret", "pipe", "real", "missing"} {
		if data, err := h.read(in(name)); err == nil {
			t.Errorf("%s was read: %q", name, data)
		}
	}
	for _, name := range []string{"folder/new", "relative/new", "../outside/new"} {
		if err := h.write(in(name), "new", 0o600); err == nil {
			t.Errorf("%s was written", name)
		}
		if err := h.remove(in(filepath.Join(filepath.Dir(name), "secret"))); err == nil {
			t.Errorf("a file beside %s was removed", name)
		}
	}
	// A link in the place of the file is replaced, and one within the home is fine.
	for _, name := range []string{"file", "pipe", "inside/new"} {
		if err := h.write(in(name), "new", 0o640); err != nil {
			t.Fatal(err)
		}
		if data, err := h.read(in(name)); err != nil || string(data) != "new" {
			t.Errorf("%s holds %q, %v", name, data, err)
		}
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 {
		t.Error("something was left outside", entries, err)
	}
	if data, err := os.ReadFile(outside + "/secret"); err != nil || string(data) != "secret" {
		t.Errorf("the file outside holds %q, %v", data, err)
	}
}

// An agent can write the list, and apt gives some names another meaning.
func TestOnlyPlainNamesGoToApt(t *testing.T) {
	for _, name := range []string{"jq", "g++", "libstdc++6", "python3.13", "libc6:arm64", "0ad"} {
		if !debianName.MatchString(name) {
			t.Errorf("%q is refused", name)
		}
	}
	for _, name := range []string{"", "-y", "--allow-unauthenticated", "-oDPkg::Pre-Invoke::=id", "/tmp/x.deb", "./x.deb", "x/y.deb", "../x.deb", "jq=1.0", "jq/sid", "curl-", "a-:arm64",
		"lib*", "?name(jq)", "~njq", "^jq", "jq$", "standard^", "jq|curl", "[a-z]", "a b", "jq\n-y", "Jq", ".deb", "+x", ":arm64", "file:/x"} {
		if debianName.MatchString(name) {
			t.Errorf("%q is accepted", name)
		}
	}
}

func TestListedPackagesReadsWhatAnEditorLeaves(t *testing.T) {
	got := listedPackages("\ufeffjq\r\ntree # shows folders\r\n\r\n# old: vim\n  zip sl")
	if want := []string{"jq", "tree", "zip", "sl"}; !slices.Equal(got, want) {
		t.Fatalf("read %q, want %q", got, want)
	}
}

func TestOnlyTheOwnersSessionsGetTheOwnersHome(t *testing.T) {
	root := t.TempDir()
	store, err := credentials.Open(filepath.Join(root, "credentials.yaml"), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	metadata := &sessionmeta.Store{Root: sessionmeta.Directory(root)}
	hosts := &channelHosts{metadata: metadata}
	chat := &channelTestChat{in: make(chan channels.Incoming), out: map[string][]string{}}
	hosts.service, err = channels.Open(t.Context(), channels.Options{
		Path: filepath.Join(root, "channels.sqlite"), Credentials: store, ReadFile: readChannelFile,
		Open: func(context.Context, channels.Channel, *enginebridge.SessionRef, enginebridge.SessionContext) (enginebridge.Session, error) {
			return nil, errors.New("no session is needed here")
		},
		Forget:     func(context.Context, string) error { return nil },
		NotifyMain: func(context.Context, string, string) error { return nil },
		Adapter:    func(string, map[string]string) (channels.Adapter, error) { return chat, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hosts.service.Close() })
	if err := hosts.service.Start(); err != nil {
		t.Fatal(err)
	}
	connection, err := hosts.service.AddConnection(t.Context(), channels.ConnectionInput{Service: "telegram", Tokens: map[string]string{"bot": "123:token"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []channels.Incoming{
		{ID: "1", Chat: channels.Chat{ID: "dm", Private: true}, From: channels.Person{ID: "1", Name: "Olive"}, Text: "/pair " + connection.PairCode},
		{ID: "2", Chat: channels.Chat{ID: "group"}, From: channels.Person{ID: "2", Name: "Gus"}, Text: "hello"},
		{ID: "3", Chat: channels.Chat{ID: "group"}, From: channels.Person{ID: "2", Name: "Gus"}, Text: "hello again"},
	} {
		in.At, in.ToMe = time.Now(), true
		chat.in <- in
	}
	scopes := map[string]string{}
	for deadline := time.Now().Add(10 * time.Second); len(scopes) < 2; time.Sleep(5 * time.Millisecond) {
		view, err := hosts.service.Overview()
		if err != nil || time.Now().After(deadline) {
			t.Fatal("the chats were not recorded", err)
		}
		for _, ch := range view.Channels {
			if ch.Chat == "group" || ch.Owner {
				scopes[ch.Chat] = "channel:" + ch.ID
			}
		}
	}
	for _, test := range []struct {
		scope string
		hosts *channelHosts
		want  bool
	}{
		{"personal", hosts, true},
		{scopes["dm"], hosts, true},
		{scopes["group"], hosts, false},
		{"channel:" + uuid.NewString(), hosts, false},
		{"task", hosts, false},
		{scopes["dm"], nil, false}, // channels are not open yet
	} {
		id := uuid.NewString()
		if err := metadata.Write(sessionmeta.Record{SessionID: id, OwnerScope: test.scope}); err != nil {
			t.Fatal(err)
		}
		if got := ownsSession(metadata, test.hosts, id); got != test.want {
			t.Errorf("scope %q belongs to the owner: %v, want %v", test.scope, got, test.want)
		}
	}
	broken := uuid.NewString()
	if err := os.WriteFile(filepath.Join(metadata.Root, broken+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ownsSession(metadata, hosts, broken) {
		t.Error("a session whose owner is unknown got the owner's home")
	}
}
