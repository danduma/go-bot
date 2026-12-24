package host

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/enginebridge"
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
	homes, err := openPersistentHomes(t.Context(), root, image)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(homes.owner.pythonError, homes.restricted.pythonError); err != nil {
		t.Fatal(err)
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
	// What is left of an older Python once the image has a newer one: its
	// packages are there, its interpreter is gone.
	aged := filepath.Join(filepath.Dir(homes.owner.python), "venv-3.2")
	if err := os.Rename(homes.owner.python, aged); err != nil {
		t.Fatal(err)
	}
	site := pythonSite(t, aged)
	if err := errors.Join(os.Rename(filepath.Dir(site), filepath.Join(aged, "lib", "python3.2")), os.RemoveAll(filepath.Join(aged, "bin"))); err != nil {
		t.Fatal(err)
	}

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
	aged := filepath.Join(filepath.Dir(homes.owner.python), "venv-3.2")
	if err := os.Rename(homes.owner.python, aged); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Dir(pythonSite(t, aged)), filepath.Join(aged, "lib", "python3.2")); err != nil {
		t.Fatal(err)
	}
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
