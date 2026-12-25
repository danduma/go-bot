package cliagents

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/executor"
	"kami/internal/testsupport/clifixture"
)

const goodCodex = `read -r line; echo '{"id":1,"result":{"userAgent":"stand-in"}}'; read -r end`
const goodAgy = `read -r line; echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}'; read -r end`

// standIn is a program that says its version and otherwise does what talk says.
func standIn(version, talk string) clifixture.File {
	return clifixture.File{Program: true, Content: "#!/bin/sh\ncase \"$*\" in *--version*) echo " + version + "; exit;; esac\n" + talk + "\n"}
}

// computer is a Host's data folder with a registry to install from.
type computer struct {
	t        *testing.T
	root     string
	folders  Folders
	registry *clifixture.Registry
	real     bool // the programs run within their real bounds

	mu     sync.Mutex
	events []Event
}

func newComputer(t *testing.T) *computer {
	t.Helper()
	c := &computer{t: t, registry: clifixture.NewRegistry(t)}
	if _, err := executor.NewVerifiedBuilder("container"); err == nil {
		// Not in /tmp, which is closed to programs within bounds.
		root, err := os.MkdirTemp("/root", "kami-installs-")
		must(t, err)
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		c.root, c.real = root, true
	} else {
		c.root = t.TempDir()
	}
	c.folders = Folders{c.root}
	return c
}

func (c *computer) programs() driver.Programs {
	if builder, err := executor.NewVerifiedBuilder("container"); err == nil {
		return builder
	}
	return clifixture.Unconfined{}
}

// open is a start of the Host.
func (c *computer) open() *Installs {
	c.t.Helper()
	store, err := OpenStore(c.folders.State())
	must(c.t, err)
	i, err := OpenInstalls(context.Background(), InstallOptions{Folders: c.folders, Store: store, Programs: c.programs(), Client: c.registry.Client, Tell: func(event Event) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.events = append(c.events, event)
	}})
	must(c.t, err)
	i.timing.room = 1
	c.t.Cleanup(i.Close)
	return i
}

func (c *computer) names() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var names []string
	for _, event := range c.events {
		names = append(names, strings.TrimPrefix(event.Name, "agent.")+" "+event.Version)
	}
	c.events = nil
	return names
}

func platform() string {
	return map[string]string{"amd64": "linux-x64", "arm64": "linux-arm64"}[runtime.GOARCH]
}

// codex publishes a version the way its vendor does: a small package, and one with
// the program for each kind of computer.
func (c *computer) codex(version, talk string) {
	c.codexWithoutProgram(version)
	c.codexProgram(version, talk)
}

func (c *computer) codexWithoutProgram(version string) {
	c.registry.Answer(npmRegistry+"@openai/codex/latest", map[string]string{"name": "@openai/codex", "version": version})
}

func (c *computer) codexProgram(version, talk string) {
	program, err := specs[0].Program("", runtime.GOARCH)
	must(c.t, err)
	c.registry.Publish("@openai/codex", version+"-"+platform(), map[string]clifixture.File{
		strings.TrimPrefix(program, "package/"): standIn(version, talk), "package.json": {Content: "{}"}, "vendor/lib/notes": {Content: "not a program"}})
}

func (c *computer) agy(version, talk string) {
	c.agyArchive(version, clifixture.Archive(map[string]clifixture.File{"antigravity": standIn(version, talk)}, ""))
}

func (c *computer) agyArchive(version string, archive []byte) {
	address := "https://storage.example/" + version + "/cli.tar.gz"
	spec, _ := SpecOf(Agy)
	c.registry.Answer(strings.ReplaceAll(spec.Manifest, "{arch}", runtime.GOARCH), map[string]string{"version": version, "url": address, "sha512": c.registry.Offer(address, archive)})
}

// both runs a test for a CLI from npm and for one that comes with a manifest.
func both(t *testing.T, test func(t *testing.T, c *computer, cli CLI, publish func(version, talk string), good string)) {
	t.Run("codex", func(t *testing.T) { c := newComputer(t); test(t, c, Codex, c.codex, goodCodex) })
	t.Run("agy", func(t *testing.T) { c := newComputer(t); test(t, c, Agy, c.agy, goodAgy) })
}

func (c *computer) installed(i *Installs, cli CLI) Installed {
	c.t.Helper()
	state, err := i.Store.Read()
	must(c.t, err)
	installed := state.Installed[cli]
	installed.unknown = nil
	return installed
}

// using checks which version is in use, and that it really starts.
func (c *computer) using(i *Installs, cli CLI, version string) {
	c.t.Helper()
	use, err := i.Use(cli)
	if err != nil {
		c.t.Fatalf("%v; want %s", err, version)
	}
	defer use.Done()
	if use.Version != version {
		c.t.Fatalf("version %s is in use, want %s", use.Version, version)
	}
	if got := c.says(i, cli, use.Version); got != version {
		c.t.Fatalf("version %s says it is %q", version, got)
	}
	if link, err := os.Readlink(c.folders.Install(cli, "current")); err != nil || link != version {
		c.t.Errorf("current leads to %q (%v), want %s", link, err, version)
	}
}

func (c *computer) says(i *Installs, cli CLI, version string) string {
	c.t.Helper()
	spec, _ := SpecOf(cli)
	program, err := spec.Program(c.folders.Install(cli, version), runtime.GOARCH)
	must(c.t, err)
	work, err := os.MkdirTemp(c.root, "says-")
	must(c.t, err)
	output, err := runToEnd(c.t.Context(), i.bounded(program, work, c.folders.Installs(), true), work, "--version")
	if err != nil {
		c.t.Fatal(err)
	}
	return output
}

func (c *computer) versions(cli CLI) []string {
	c.t.Helper()
	entries, err := os.ReadDir(c.folders.Install(cli, ""))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names
}

func (c *computer) install(i *Installs, cli CLI, want string) {
	c.t.Helper()
	if version, err := i.Install(c.t.Context(), cli); err != nil || version != want {
		c.t.Fatalf("installed %q, want %s: %v", version, want, err)
	}
}

func (c *computer) update(i *Installs, cli CLI, want string) {
	c.t.Helper()
	if version, err := i.Update(c.t.Context(), cli); err != nil || version != want {
		c.t.Fatalf("updated to %q, want %s: %v", version, want, err)
	}
}

func same[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

func TestInstallAndUpdate(t *testing.T) {
	both(t, func(t *testing.T, c *computer, cli CLI, publish func(string, string), good string) {
		publish("1.0.0", good)
		i := c.open()
		if _, err := i.Use(cli); err == nil {
			t.Fatal("a CLI that nobody asked for is there")
		}
		c.install(i, cli, "1.0.0")
		c.using(i, cli, "1.0.0")
		same(t, "events", c.names(), []string{"install.started 1.0.0", "install.completed 1.0.0"})

		before := c.registry.Downloads()
		c.install(i, cli, "1.0.0")
		c.update(i, cli, "1.0.0")
		same(t, "downloads for the same version", c.registry.Downloads(), before)
		same(t, "events", c.names(), nil)

		publish("1.1.0", good)
		c.install(i, cli, "1.0.0") // is satisfied with what there is
		c.update(i, cli, "1.1.0")
		c.using(i, cli, "1.1.0")
		same(t, "events", c.names(), []string{"update.found 1.1.0", "update.started 1.1.0", "update.completed 1.1.0"})
		publish("1.2.0", good)
		c.update(i, cli, "1.2.0")
		same(t, "state", c.installed(i, cli), Installed{Version: "1.2.0", Previous: "1.1.0"})
		same(t, "versions on disk", c.versions(cli), []string{"1.1.0", "1.2.0"})

		// The vendor takes a version back. The one before is still here.
		before = c.registry.Downloads()
		publish("1.1.0", good)
		c.update(i, cli, "1.1.0")
		c.using(i, cli, "1.1.0")
		same(t, "downloads for a version that is here", c.registry.Downloads(), before)

		left, err := os.ReadDir(c.folders.staging(string(cli)))
		must(t, err)
		if len(left) != 1 || left[0].Name() != "lock" {
			t.Errorf("left in the staging folder: %v", left)
		}
		i.Close()
		c.using(c.open(), cli, "1.1.0")
	})
}

func TestABrokenDownloadLeavesTheVersionInUseAlone(t *testing.T) {
	both(t, func(t *testing.T, c *computer, cli CLI, publish func(string, string), good string) {
		publish("1.0.0", good)
		i := c.open()
		c.install(i, cli, "1.0.0")
		publish("1.1.0", good)
		for _, fault := range []clifixture.Fault{clifixture.Down, clifixture.Gone, clifixture.Half, clifixture.Stall, clifixture.Slow, clifixture.Wrong} {
			c.names()
			c.registry.Fail(fault)
			i.timing.stall, i.timing.pace = usualTiming.stall, usualTiming.pace
			if fault == clifixture.Stall || fault == clifixture.Slow {
				i.timing.stall, i.timing.pace = 500*time.Millisecond, 1<<10
			}
			version, err := i.Update(t.Context(), cli)
			if err == nil || version != "1.0.0" {
				t.Fatalf("%s: %s %v", fault, version, err)
			}
			want := Installed{Version: "1.0.0"}
			if fault == clifixture.Wrong {
				want.Trial = &Trial{Version: "1.1.0", Failures: 1} // Perhaps the vendor's mistake.
			} else if !errors.As(err, new(passing)) {
				t.Errorf("%s is taken for a fault of the version: %v", fault, err)
			}
			same(t, string(fault), c.installed(i, cli), want)
			same(t, string(fault)+": versions on disk", c.versions(cli), []string{"1.0.0"})
			events := []string{"update.found 1.1.0", "update.started 1.1.0", "update.failed 1.1.0"}
			if fault == clifixture.Down {
				events = nil
			}
			same(t, string(fault)+": events", c.names(), events)
			c.using(i, cli, "1.0.0")
		}
		c.registry.Fail(clifixture.Fine)
		c.update(i, cli, "1.1.0")
		c.using(i, cli, "1.1.0")
	})
}

func TestAnArchiveWithAnotherSumIsRefused(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	// Whole and in working order, but not what the vendor signed for.
	c.registry.Offer("https://storage.example/1.0.0/cli.tar.gz", clifixture.Archive(map[string]clifixture.File{"antigravity": standIn("1.0.0", "echo other;"+goodAgy)}, ""))
	i := c.open()
	if _, err := i.Install(t.Context(), Agy); err == nil || !strings.Contains(err.Error(), "sha512") {
		t.Fatal(err)
	}
	same(t, "state", c.installed(i, Agy), Installed{Trial: &Trial{Version: "1.0.0", Failures: 1}})
	same(t, "versions on disk", c.versions(Agy), nil)

	c.agy("1.0.0", goodAgy)
	spec, _ := SpecOf(Agy)
	manifest := strings.ReplaceAll(spec.Manifest, "{arch}", runtime.GOARCH)
	for _, bad := range []map[string]string{
		{"version": "1.0.0", "url": "http://storage.example/1.0.0/cli.tar.gz"}, {"version": "1.0.0", "url": "file:///etc/passwd"}, {"version": "current", "url": "https://storage.example/1.0.0/cli.tar.gz"},
		{"version": "1/../../x", "url": "https://storage.example/1.0.0/cli.tar.gz"}, {"version": ""}, {},
	} {
		c.registry.Answer(manifest, bad)
		if version, err := i.Install(t.Context(), Agy); err == nil {
			t.Errorf("%v was installed as %q", bad, version)
		}
	}
	same(t, "versions on disk", c.versions(Agy), nil)
}

// An archive cannot write outside its folder.
func TestAnArchiveStaysInItsFolder(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"../out", "/out", "a/../../out"} {
		must(t, os.MkdirAll(folder+"/in", 0o755))
		err := unpack(strings.NewReader(string(clifixture.Archive(map[string]clifixture.File{name: {Content: "x"}}, ""))), folder+"/in", &allowance{left: 1 << 20})
		if _, found := os.Lstat(folder + "/out"); err == nil || found == nil {
			t.Errorf("%s: %v, written outside: %t", name, err, found == nil)
		}
	}
}

func TestAVersionThatDoesNotStartIsHeld(t *testing.T) {
	bad := map[string]string{
		"ends at once":         "echo 'cannot find a library' >&2; exit 127",
		"crashes":              "kill -SEGV $$",
		"answers with a fault": `read -r line; echo '{"id":1,"error":{"message":"unknown method"}}'; read -r end`,
		"speaks another way":   `read -r line; echo '{"id":1,"result":{"protocolVersion":2}}'; read -r end`,
	}
	for name, talk := range bad {
		t.Run(name, func(t *testing.T) {
			both(t, func(t *testing.T, c *computer, cli CLI, publish func(string, string), good string) {
				publish("1.0.0", good)
				i := c.open()
				c.install(i, cli, "1.0.0")
				c.names()
				publish("1.1.0", talk)
				if version, err := i.Update(t.Context(), cli); err == nil || version != "1.0.0" {
					t.Fatalf("%s %v", version, err)
				} else if name == "ends at once" && (!strings.Contains(err.Error(), "cannot find a library") || !strings.Contains(err.Error(), "code 127")) {
					t.Errorf("the CLI's own words are missing: %v", err)
				}
				same(t, "state", c.installed(i, cli), Installed{Version: "1.0.0", Held: []string{"1.1.0"}})
				same(t, "events", c.names(), []string{"update.found 1.1.0", "update.started 1.1.0", "update.failed 1.1.0", "update.held 1.1.0"})
				before := c.registry.Downloads()
				c.update(i, cli, "1.0.0")
				same(t, "downloads of a held version", c.registry.Downloads(), before)
				c.using(i, cli, "1.0.0")
				publish("1.2.0", good)
				c.update(i, cli, "1.2.0")
				c.using(i, cli, "1.2.0")
				same(t, "previous", c.installed(i, cli).Previous, "1.0.0")
			})
		})
	}
}

func TestAFirstVersionThatDoesNotStart(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", "echo 'needs a newer Linux' >&2; exit 1")
	i := c.open()
	if version, err := i.Install(t.Context(), Agy); err == nil || version != "" || !strings.Contains(err.Error(), "needs a newer Linux") {
		t.Fatalf("%q %v", version, err)
	}
	same(t, "events", c.names(), []string{"install.started 1.0.0", "install.failed 1.0.0"})
	// There is no other version to compare it with, so the computer may be the reason.
	for range attempts - 1 {
		same(t, "held", c.installed(i, Agy).Held, nil)
		if version, err := i.Update(t.Context(), Agy); err == nil || version != "" {
			t.Errorf("the loop: %q %v", version, err)
		}
	}
	same(t, "held", c.installed(i, Agy).Held, []string{"1.0.0"})
	before := c.registry.Downloads()
	if version, err := i.Update(t.Context(), Agy); err == nil || version != "" {
		t.Errorf("the loop: %q %v", version, err)
	}
	same(t, "downloads of a held version", c.registry.Downloads(), before)
	// Somebody who asks again gets another attempt: there is nothing to lose.
	c.agy("1.0.0", goodAgy)
	c.install(i, Agy, "1.0.0")
	c.using(i, Agy, "1.0.0")
	same(t, "state", c.installed(i, Agy), Installed{Version: "1.0.0"})
}

// Codex publishes the program for each kind of computer some minutes after the
// package that counts as the latest version.
func TestAVersionThatIsNotCompleteYet(t *testing.T) {
	c := newComputer(t)
	c.codex("1.0.0", goodCodex)
	i := c.open()
	c.install(i, Codex, "1.0.0")
	c.names()
	c.codexWithoutProgram("1.1.0")
	for range attempts + 1 {
		if version, err := i.Update(t.Context(), Codex); version != "1.0.0" || !errors.As(err, new(unreachable)) || !strings.Contains(err.Error(), "404") {
			t.Fatalf("%s %v", version, err)
		}
	}
	same(t, "state", c.installed(i, Codex), Installed{Version: "1.0.0"})
	same(t, "events", c.names(), nil)
	c.codexProgram("1.1.0", goodCodex)
	c.update(i, Codex, "1.1.0")
	c.using(i, Codex, "1.1.0")
}

func TestAnArchiveWithoutTheProgramIsHeld(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	c.agyArchive("2.0.0", clifixture.Archive(map[string]clifixture.File{"bin/antigravity": standIn("2.0.0", goodAgy)}, ""))
	if version, err := i.Update(t.Context(), Agy); version != "1.0.0" || err == nil || !strings.Contains(err.Error(), "the program is missing") {
		t.Fatalf("%s %v", version, err)
	}
	same(t, "state", c.installed(i, Agy), Installed{Version: "1.0.0", Held: []string{"2.0.0"}})
}

// OpenCode's address names the npm package, and npm has another one under the old name.
func TestOpenCodesLatestVersion(t *testing.T) {
	c := newComputer(t)
	i := c.open()
	spec, _ := SpecOf(OpenCode)
	part, _, _ := strings.Cut(spec.parts[runtime.GOARCH], "/{version}")
	c.registry.Publish(part, "2.6.7", map[string]clifixture.File{"bin/opencode": standIn("2.6.7", "")})
	named := func(name, distribution string) {
		c.registry.Answer(spec.Latest, map[string]any{"distribution": distribution, "version": "2.6.7", "metadata": map[string]string{"package": name}})
	}
	named("@opencode/cli", "npm")
	if found, err := i.latest(t.Context(), spec); err != nil || found.Version != "2.6.7" || !strings.Contains(found.URL, part) || len(found.SHA512) != 128 {
		t.Errorf("%+v %v", found, err)
	}
	for _, other := range [][2]string{{"opencode-next", "npm"}, {"@opencode/cli", "github"}} {
		named(other[0], other[1])
		if found, err := i.latest(t.Context(), spec); err == nil || !strings.Contains(err.Error(), "does not know") {
			t.Errorf("%v: %+v %v", other, found, err)
		}
	}
}

// The kernel can end a program for its memory, and a busy computer can be slow. That
// may be the version's fault or not, so it gets more than one chance, but not
// endlessly many.
func TestAVersionInDoubtGetsMoreChances(t *testing.T) {
	for name, talk := range map[string]string{"killed": "kill -KILL $$", "silent": "read -r line; exec sleep 60"} {
		t.Run(name, func(t *testing.T) {
			c := newComputer(t)
			c.agy("1.0.0", goodAgy)
			i := c.open()
			c.install(i, Agy, "1.0.0")
			i.timing.check = 2 * time.Second
			c.agy("1.1.0", talk)
			for attempt := range attempts {
				same(t, fmt.Sprintf("held before attempt %d", attempt+1), c.installed(i, Agy).Held, nil)
				if version, err := i.Update(t.Context(), Agy); err == nil || version != "1.0.0" {
					t.Fatalf("%s %v", version, err)
				}
			}
			same(t, "held", c.installed(i, Agy).Held, []string{"1.1.0"})
			c.update(i, Agy, "1.0.0")
		})
	}
}

func TestAnUpdateWhileATaskRuns(t *testing.T) {
	both(t, func(t *testing.T, c *computer, cli CLI, publish func(string, string), good string) {
		publish("1.0.0", good)
		i := c.open()
		c.install(i, cli, "1.0.0")
		use, err := i.Use(cli)
		must(t, err)
		second, err := i.Use(cli)
		must(t, err)
		spec, _ := SpecOf(cli)
		program, err := spec.Program(c.folders.Install(cli, use.Version), runtime.GOARCH)
		must(t, err)
		work := filepath.Join(c.root, "task")
		must(t, os.MkdirAll(work, 0o700))
		p, err := driver.Start(i.bounded(program, work, c.folders.Installs(), true), work, "work")
		must(t, err)
		defer func() { _ = p.Stop(nil) }()
		for _, version := range []string{"1.1.0", "1.2.0", "1.3.0"} {
			if use.Outdated() != (version != "1.1.0") {
				t.Errorf("before %s: outdated is %t", version, use.Outdated())
			}
			publish(version, good)
			c.update(i, cli, version)
		}
		same(t, "versions on disk", c.versions(cli), []string{"1.0.0", "1.2.0", "1.3.0"})
		same(t, "the task's version", c.says(i, cli, "1.0.0"), "1.0.0")
		must(t, p.WriteLine(t.Context(), []byte("go on")))
		if line, err := p.ReadLine(); err != nil || len(line) == 0 {
			t.Errorf("the task does not go on: %s %v", line, err)
		}
		use.Done()
		use.Done() // counts once
		i.working.Wait()
		same(t, "versions while one process is left", c.versions(cli), []string{"1.0.0", "1.2.0", "1.3.0"})
		second.Done()
		i.working.Wait()
		same(t, "versions after the last process", c.versions(cli), []string{"1.2.0", "1.3.0"})
	})
}

func TestCallersShareOneInstallation(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	var wait sync.WaitGroup
	impatient, leave := context.WithCancel(t.Context())
	started := make(chan struct{})
	i.Tell = func(event Event) {
		if event.Name == "agent.install.started" {
			close(started) // and panics if there is a second one
		}
	}
	wait.Go(func() {
		if _, err := i.Install(impatient, Agy); err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
	<-started
	leave() // The one that began it goes away.
	for range 5 {
		wait.Go(func() {
			if version, err := i.Install(t.Context(), Agy); err != nil || version != "1.0.0" {
				t.Errorf("%q %v", version, err)
			}
		})
	}
	wait.Wait()
	same(t, "downloads", c.registry.Downloads(), 1)
}

// While one container replaces the other, both can have the data folder.
func TestTwoHostsAtOnce(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	hosts := []*Installs{c.open(), c.open(), c.open()}
	var wait sync.WaitGroup
	for _, version := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		c.agy(version, goodAgy)
		for _, host := range hosts {
			wait.Go(func() {
				if got, err := host.Install(t.Context(), Agy); err != nil || got == "" {
					t.Errorf("%q %v", got, err)
				}
				if got, err := host.Update(t.Context(), Agy); err != nil || got != version {
					t.Errorf("%q %v, want %s", got, err, version)
				}
			})
		}
		wait.Wait()
		for _, host := range hosts {
			c.using(host, Agy, version)
		}
	}
	same(t, "downloads", c.registry.Downloads(), 3)
	same(t, "versions on disk", c.versions(Agy), []string{"1.1.0", "1.2.0"})
}

func TestGoingBackToTheVersionBefore(t *testing.T) {
	both(t, func(t *testing.T, c *computer, cli CLI, publish func(string, string), good string) {
		publish("1.0.0", good)
		i := c.open()
		c.install(i, cli, "1.0.0")
		if version, err := i.Hold(cli, "1.0.0"); !errors.Is(err, ErrNoOther) || version != "1.0.0" {
			t.Errorf("held the only version: %q %v", version, err)
		}
		same(t, "state", c.installed(i, cli), Installed{Version: "1.0.0"})
		publish("1.1.0", good)
		c.update(i, cli, "1.1.0")
		c.names()

		hold := func(version, want string) {
			t.Helper()
			if got, err := i.Hold(cli, version); err != nil || got != want {
				t.Fatalf("held %s: %q %v, want %s", version, got, err, want)
			}
			c.using(i, cli, want)
		}
		hold("1.0.0", "1.1.0") // An old process fails, which says nothing about the new version.
		same(t, "held", c.installed(i, cli).Held, nil)
		failing, err := i.Use(cli)
		must(t, err)
		hold("1.1.0", "1.0.0")
		hold("1.1.0", "1.0.0") // A second run fails in the same way.
		same(t, "outdated", failing.Outdated(), true)
		failing.Done()
		i.working.Wait()
		same(t, "events", c.names(), []string{"update.held 1.1.0"})
		c.update(i, cli, "1.0.0") // The updates do not come back to it.
		if version, err := i.Hold(cli, "1.0.0"); !errors.Is(err, ErrNoOther) || version != "1.0.0" {
			t.Errorf("went back to a held version: %q %v", version, err)
		}
		i.Close()
		i = c.open()
		c.using(i, cli, "1.0.0")

		// The version before fails too, so the newer one was not to blame.
		if version, err := i.Release(cli, "1.1.0"); err != nil || version != "1.1.0" {
			t.Fatalf("%q %v", version, err)
		}
		c.using(i, cli, "1.1.0")
		same(t, "state", c.installed(i, cli), Installed{Version: "1.1.0", Previous: "1.0.0"})

		// Held again, and then a newer version comes.
		hold("1.1.0", "1.0.0")
		publish("1.2.0", good)
		c.update(i, cli, "1.2.0")
		c.using(i, cli, "1.2.0")
		same(t, "state", c.installed(i, cli), Installed{Version: "1.2.0", Previous: "1.0.0", Held: []string{"1.1.0"}})
		same(t, "versions on disk", c.versions(cli), []string{"1.0.0", "1.2.0"})
		if version, err := i.Release(cli, "1.1.0"); err != nil || version != "1.2.0" {
			t.Errorf("released to %q %v", version, err)
		}
		hold("1.1.0", "1.2.0") // The process of an old version again.
	})
}

func TestADamagedInstallationIsReplaced(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	c.agy("1.1.0", goodAgy)
	c.update(i, Agy, "1.1.0")
	program := c.folders.Install(Agy, "1.1.0") + "/antigravity"
	must(t, os.Chmod(program, 0)) // An owner's task can do that, though nothing worse.
	c.using(i, Agy, "1.1.0")

	// As in a backup from a computer of another kind.
	other := map[string]byte{"arm64": 62, "amd64": 183}[runtime.GOARCH]
	header := append([]byte("\x7fELF\x02\x01\x01"), make([]byte, 57)...)
	header[16], header[18], header[20], header[52] = 2, other, 1, 64
	must(t, os.Chmod(program, 0o755))
	must(t, os.WriteFile(program, header, 0o755))
	i.Close()
	i = c.open()
	c.using(i, Agy, "1.0.0")
	c.update(i, Agy, "1.1.0")
	c.using(i, Agy, "1.1.0")

	for _, version := range c.versions(Agy) {
		must(t, os.RemoveAll(c.folders.Install(Agy, version)))
	}
	i.Close()
	i = c.open()
	if _, err := i.Use(Agy); err == nil {
		t.Error("a version that is gone is in use")
	}
	c.install(i, Agy, "1.1.0")
	c.using(i, Agy, "1.1.0")
}

// What a crash leaves between any two steps, put there by hand. TestPowerLoss in
// crash_test.go finds the steps by chance.
func TestStartsAfterACrash(t *testing.T) {
	both(t, func(t *testing.T, c *computer, cli CLI, publish func(string, string), good string) {
		publish("1.0.0", good)
		i := c.open()
		c.install(i, cli, "1.0.0")
		before, err := os.ReadFile(c.folders.State())
		must(t, err)
		publish("1.1.0", good)
		c.update(i, cli, "1.1.0")
		i.Close()

		// The version has its place, but agents.json was not written.
		must(t, os.WriteFile(c.folders.State(), before, 0o600))
		downloads := c.registry.Downloads()
		i = c.open()
		c.using(i, cli, "1.0.0")
		c.update(i, cli, "1.1.0")
		same(t, "downloads of a version that is here", c.registry.Downloads(), downloads)

		// The new version is in use, but the oldest was not removed.
		must(t, os.MkdirAll(c.folders.Install(cli, "0.9.0"), 0o755))
		i.Close()
		i = c.open()
		c.update(i, cli, "1.1.0")
		same(t, "versions on disk without a newer one", c.versions(cli), []string{"1.0.0", "1.1.0"})

		// agents.json was written, but the link was not, and half of the next version
		// and of an old one are lying about.
		must(t, os.Remove(c.folders.Install(cli, "current")))
		must(t, os.Symlink("1.0.0", c.folders.Install(cli, "current")))
		for _, folder := range []string{"new/node_modules", "work/try-1", "old/1/0.9.0", "gone/2/0.8.0"} {
			must(t, os.MkdirAll(c.folders.staging(string(cli), folder), 0o700))
			must(t, os.WriteFile(c.folders.staging(string(cli), folder, "half"), []byte("ha"), 0o600))
		}
		i.Close()
		i = c.open()
		c.using(i, cli, "1.1.0")
		publish("1.2.0", good)
		c.update(i, cli, "1.2.0")
		c.using(i, cli, "1.2.0")
		if _, err := os.Lstat(c.folders.Install(cli, "1.2.0") + "/half"); err == nil {
			t.Error("a file of the broken installation is in the new one")
		}
		if _, err := os.Lstat(c.folders.staging(string(cli), "gone")); err == nil {
			t.Error("what was being removed is still there")
		}
	})
}

func TestTheDiskIsAlmostFull(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	c.agy("1.1.0", goodAgy)
	i.timing.room = 1 << 60
	before := c.registry.Downloads()
	if version, err := i.Update(t.Context(), Agy); version != "1.0.0" || !errors.As(err, new(passing)) || !strings.Contains(err.Error(), "too full") {
		t.Fatalf("%q %v", version, err)
	}
	same(t, "downloads without room", c.registry.Downloads(), before)
	c.using(i, Agy, "1.0.0")
	i.timing.room = 1
	c.update(i, Agy, "1.1.0")
}

func TestTheLoop(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	c.codex("1.0.0", goodCodex)
	i := c.open()
	i.timing.look, i.timing.every, i.timing.retry = 10*time.Millisecond, 100*time.Millisecond, 20*time.Millisecond
	account := NewAccount(Agy, "mine", SignedIn)
	_, err := i.Store.Update(func(s *State) error { s.Accounts = append(s.Accounts, account); return nil })
	must(t, err)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); i.Run(ctx) }()
	reaches := func(version string) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); c.installed(i, Agy).Version != version; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s was not installed: %+v %v", version, c.installed(i, Agy), c.names())
			}
		}
	}
	c.registry.Fail(clifixture.Half)
	time.Sleep(200 * time.Millisecond)
	c.registry.Fail(clifixture.Fine)
	reaches("1.0.0")
	c.registry.Fail(clifixture.Down)
	c.agy("1.1.0", goodAgy)
	time.Sleep(200 * time.Millisecond)
	same(t, "version while offline", c.installed(i, Agy).Version, "1.0.0")
	c.registry.Fail(clifixture.Fine)
	reaches("1.1.0")
	if _, used := i.wanted(); used != nil || c.installed(i, Codex).Version != "" || len(c.versions(Codex)) > 0 {
		t.Error("a CLI that nobody uses was installed")
	}
	stop()
	<-done
}

func TestPausesAfterFailures(t *testing.T) {
	i := &Installs{timing: usualTiming}
	offline, broken := unreachable{passing{errors.New("no network")}}, fmt.Errorf("install: %w", passing{errors.New("half a file")})
	for before, want := range []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 6 * time.Hour, 6 * time.Hour} {
		same(t, fmt.Sprintf("offline %d times", before), i.pause(offline, before), 15*time.Minute)
		same(t, fmt.Sprintf("broken %d times", before), i.pause(broken, before), want)
	}
	same(t, "held", i.pause(errors.New("does not start"), 0), 6*time.Hour)
}

func TestHeldKeepsTheLast(t *testing.T) {
	var versions []string
	for number := range 15 {
		versions = held(versions, fmt.Sprint(number))
	}
	versions = held(versions, "7")
	if len(versions) != 10 || versions[9] != "7" || slices.Contains(versions[:9], "7") {
		t.Error(versions)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
