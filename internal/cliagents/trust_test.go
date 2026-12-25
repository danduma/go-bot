package cliagents

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/internal/testsupport/clifixture"
)

// Which version is to be trusted, and what a bad one can do to the rest.

// When the computer is the reason, the version in use fails as well.
func TestAVersionIsNotBlamedForTheComputer(t *testing.T) {
	c := newComputer(t)
	busy := c.root + ".busy" // outside the data folder, which is closed to a version on trial
	t.Cleanup(func() { _ = os.Remove(busy) })
	talk := "if [ -e " + busy + " ]; then echo 'cannot fork' >&2; exit 1; fi\n" + goodAgy
	c.agy("1.0.0", talk)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	c.agy("1.1.0", talk)
	must(t, os.WriteFile(busy, nil, 0o644))
	for range attempts + 1 {
		if version, err := i.Update(t.Context(), Agy); version != "1.0.0" || !errors.As(err, new(passing)) || !strings.Contains(err.Error(), "does not pass now either") {
			t.Fatalf("%q %v", version, err)
		}
		same(t, "state", c.installed(i, Agy), Installed{Version: "1.0.0"})
	}
	must(t, os.Remove(busy))
	c.update(i, Agy, "1.1.0")
	c.using(i, Agy, "1.1.0")
}

func TestAVersionThatWritesWithoutEnd(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	flood := map[string]string{
		"1.1.0": "#!/bin/sh\nexec cat /dev/zero\n", // to --version already
		"1.2.0": standIn("1.2.0", "exec cat /dev/zero").Content,
		"1.3.0": standIn("1.3.0", "exec yes").Content,
	}
	for _, version := range []string{"1.1.0", "1.2.0", "1.3.0"} {
		c.agyArchive(version, clifixture.Archive(map[string]clifixture.File{"antigravity": {Program: true, Content: flood[version]}}, ""))
		began := time.Now()
		if got, err := i.Update(t.Context(), Agy); got != "1.0.0" || err == nil || !strings.Contains(err.Error(), "wrote more than") {
			t.Errorf("%s: %q %.300v", version, got, err)
		}
		if took := time.Since(began); took > 30*time.Second {
			t.Errorf("%s: it took %s", version, took)
		}
	}
	same(t, "held", c.installed(i, Agy).Held, []string{"1.1.0", "1.2.0", "1.3.0"})
}

// A broken version may be why the Host ended, so it is not tried at every start.
func TestAHostThatEndsDuringATrial(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	i.Close()
	c.agy("1.1.0", "sleep 30")
	executable, err := os.Executable()
	must(t, err)
	for attempt := range attempts {
		command := exec.Command(executable)
		command.Env = append(os.Environ(), updaterVariable+"="+c.root, registryVariable+"="+c.registry.URL, cliVariable+"=agy", impatientVariable+"=1")
		must(t, command.Start())
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if trial := c.installed(i, Agy).Trial; trial != nil && trial.Failures == attempt+1 {
				break
			} else if time.Now().After(end) {
				killAll(t, command.Process.Pid)
				t.Fatalf("attempt %d was not saved: %+v", attempt+1, trial)
			}
		}
		killAll(t, command.Process.Pid)
		_ = command.Wait()
		i = c.open()
		c.using(i, Agy, "1.0.0")
		if attempt < attempts-1 {
			c.waits(i, Agy, "1.0.0")
		}
		i.Close()
	}
	i = c.open()
	before := c.registry.Downloads()
	if version, err := i.Update(t.Context(), Agy); version != "1.0.0" || err == nil {
		t.Errorf("%q %v", version, err)
	}
	c.update(i, Agy, "1.0.0")
	same(t, "downloads", c.registry.Downloads(), before)
	same(t, "state", c.installed(i, Agy), Installed{Version: "1.0.0", Held: []string{"1.1.0"}})
}

func TestTheLastVersionThatWorkedStays(t *testing.T) {
	c := newComputer(t)
	run := func(i *Installs, version string) *Use {
		t.Helper()
		use, err := i.Use(Agy)
		must(t, err)
		if use.Version != version {
			t.Fatalf("%s is in use, want %s", use.Version, version)
		}
		return use
	}
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	use := run(i, "1.0.0")
	must(t, use.Completed())
	must(t, use.Completed())
	use.Done()
	// Three releases pass the check and fail at work.
	for _, version := range []string{"1.1.0", "1.2.0", "1.3.0"} {
		c.agy(version, goodAgy)
		c.update(i, Agy, version)
	}
	same(t, "versions on disk", c.versions(Agy), []string{"1.0.0", "1.2.0", "1.3.0"})
	if version, err := i.Hold(Agy, "1.3.0"); err != nil || version != "1.0.0" {
		t.Fatalf("went back to %q %v", version, err)
	}
	c.using(i, Agy, "1.0.0")
	if version, err := i.Release(Agy, "1.3.0"); err != nil || version != "1.3.0" {
		t.Fatalf("%q %v", version, err)
	}
	// The newest that has worked takes its place, and an older process does not take it back.
	old := run(i, "1.3.0")
	c.agy("1.4.0", goodAgy)
	c.update(i, Agy, "1.4.0")
	use = run(i, "1.4.0")
	must(t, use.Completed())
	must(t, old.Completed())
	same(t, "state", c.installed(i, Agy), Installed{Version: "1.4.0", Previous: "1.3.0", Worked: "1.4.0"})
	old.Done()
	use.Done()
	c.agy("1.5.0", goodAgy)
	c.update(i, Agy, "1.5.0")
	c.agy("1.6.0", goodAgy)
	c.update(i, Agy, "1.6.0")
	same(t, "versions on disk", c.versions(Agy), []string{"1.4.0", "1.5.0", "1.6.0"})

	// Two are damaged at once.
	for _, version := range []string{"1.5.0", "1.6.0"} {
		must(t, os.RemoveAll(c.folders.Install(Agy, version)))
	}
	i.Close()
	i = c.open()
	c.using(i, Agy, "1.4.0")
	// The only version that has worked fails now. One that is held is no help.
	if version, err := i.Hold(Agy, "1.4.0"); !errors.Is(err, ErrNoOther) || version != "1.4.0" {
		t.Errorf("%q %v", version, err)
	}
}

// The files are there, but reading them fails for a moment.
func TestAReadErrorForgetsNothing(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	c.agy("1.1.0", goodAgy)
	c.update(i, Agy, "1.1.0")
	folder := c.folders.Install(Agy, "1.1.0")
	must(t, os.Rename(folder, c.root+"/aside"))
	must(t, os.Symlink("1.1.0", folder)) // leads to itself, so opening it fails
	want := c.installed(i, Agy)
	i.Close()
	i = c.open()
	before := c.registry.Downloads()
	if version, err := i.Update(t.Context(), Agy); version != "1.1.0" {
		t.Errorf("%q %v", version, err)
	}
	if version, err := i.Install(t.Context(), Agy); version != "1.1.0" {
		t.Errorf("%q %v", version, err)
	}
	same(t, "state", c.installed(i, Agy), want)
	same(t, "downloads", c.registry.Downloads(), before)
	must(t, os.Remove(folder))
	must(t, os.Rename(c.root+"/aside", folder))
	c.using(i, Agy, "1.1.0")
}

func TestOneCLIHoldsUpNoOther(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	c.codex("1.0.0", goodCodex)
	c.registry.FailFor("openai/codex/-/", clifixture.Stall)
	i := c.open()
	i.timing.look, i.timing.retry = 10*time.Millisecond, 10*time.Millisecond
	_, err := i.Store.Update(func(s *State) error {
		s.Accounts = append(s.Accounts, NewAccount(Codex, "first", SignedIn), NewAccount(Agy, "second", SignedIn))
		return nil
	})
	must(t, err)
	go i.Run(t.Context())
	for end := time.Now().Add(20 * time.Second); c.installed(i, Agy).Version == ""; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a download that does not arrive holds up another CLI")
		}
	}
	if c.registry.Downloads() < 2 || c.installed(i, Codex).Version != "" {
		t.Error("the slow download was not under way")
	}
}

// Somebody adds an account while there is no network.
func TestAFirstInstallationWithoutANetwork(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	c.codex("1.0.0", goodCodex)
	i := c.open()
	i.timing.look, i.timing.retry = 10*time.Millisecond, 50*time.Millisecond // the next round is in 6 hours
	add := func(cli CLI) {
		_, err := i.Store.Update(func(s *State) error { s.Accounts = append(s.Accounts, NewAccount(cli, "mine", SignedIn)); return nil })
		must(t, err)
	}
	reaches := func(cli CLI) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); c.installed(i, cli).Version == ""; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s was not installed", cli)
			}
		}
	}
	add(Codex)
	go i.Run(t.Context())
	reaches(Codex)
	c.registry.Fail(clifixture.Down)
	if version, err := i.Install(t.Context(), Agy); err == nil {
		t.Fatal(version)
	}
	add(Agy)
	time.Sleep(100 * time.Millisecond)
	c.registry.Fail(clifixture.Fine)
	reaches(Agy)
}

func TestAnUnsafeAddressIsNotFollowed(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	address := "https://storage.example/1.0.0/cli.tar.gz"
	c.registry.Offer("http://mirror.example/cli.tar.gz", []byte("anything"))
	c.registry.Move(address, "http://mirror.example/cli.tar.gz")
	if version, err := i.Install(t.Context(), Agy); err == nil || !strings.Contains(err.Error(), "not safe") {
		t.Fatalf("%q %v", version, err)
	}
	same(t, "downloads", c.registry.Downloads(), 1)
	c.registry.Move(address, "https://mirror.example/cli.tar.gz")
	c.registry.Offer("https://mirror.example/cli.tar.gz", clifixture.Archive(map[string]clifixture.File{"antigravity": standIn("1.0.0", goodAgy)}, ""))
	c.install(i, Agy, "1.0.0")
}

func TestAVersionThatSaysItIsAnother(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	c.agyArchive("1.1.0", clifixture.Archive(map[string]clifixture.File{"antigravity": standIn("1.0.0", goodAgy)}, ""))
	if version, err := i.Update(t.Context(), Agy); version != "1.0.0" || err == nil || !strings.Contains(err.Error(), "was announced as 1.1.0") {
		t.Errorf("%q %v", version, err)
	}
	same(t, "state", c.installed(i, Agy), Installed{Version: "1.0.0", Held: []string{"1.1.0"}})

	for _, line := range []string{"codex-cli 0.180.0", "0.180.0 (Claude Code)", "opencode v0.180.0", "0.180.0", "a warning\nVersion: 0.180.0."} {
		if !saysVersion(line, "0.180.0") {
			t.Errorf("%q does not say it", line)
		}
	}
	for _, line := range []string{"", "0.180.1", "10.180.0", "0.180.0-alpha.1", "0.180.0.1"} {
		if saysVersion(line, "0.180.0") {
			t.Errorf("%q says it", line)
		}
	}
}

// The vendor's sum is right, but the archive is of no use. It must not be downloaded
// every six hours for ever.
func TestABrokenArchiveIsHeldInTheEnd(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	whole := clifixture.Archive(map[string]clifixture.File{"antigravity": standIn("1.1.0", goodAgy)}, "")
	for number, archive := range [][]byte{[]byte("<html>not found</html>"), whole[:len(whole)/2], clifixture.Archive(map[string]clifixture.File{"../antigravity": standIn("1.3.0", goodAgy)}, "")} {
		version := fmt.Sprintf("1.%d.0", number+1)
		c.agyArchive(version, archive)
		for attempt := range attempts {
			if trial := c.installed(i, Agy).Trial; attempt > 0 && (trial == nil || trial.Failures != attempt) {
				t.Errorf("%s: after %d attempts: %+v", version, attempt, trial)
			}
			if got, err := i.Update(t.Context(), Agy); got != "1.0.0" || err == nil {
				t.Fatalf("%q %v", got, err)
			}
		}
		before := c.registry.Downloads()
		c.update(i, Agy, "1.0.0")
		same(t, "downloads", c.registry.Downloads(), before)
	}
	same(t, "state", c.installed(i, Agy), Installed{Version: "1.0.0", Held: []string{"1.1.0", "1.2.0", "1.3.0"}})
}

// sparse is an archive with one file that has nothing in it but says it is large.
func sparse(name string, size int64) []byte {
	block := func(name string, kind byte, content string) []byte {
		header := make([]byte, 512)
		copy(header, name)
		copy(header[100:], "0000755\x000000000\x000000000\x00"+fmt.Sprintf("%011o\x00", len(content))+"00000000000\x00        ")
		header[156] = kind
		copy(header[257:], "ustar\x0000")
		sum := 0
		for _, each := range header {
			sum += int(each)
		}
		copy(header[148:], fmt.Sprintf("%06o\x00 ", sum))
		return append(append(header, content...), make([]byte, (512-len(content)%512)%512)...)
	}
	records := ""
	for _, record := range []string{fmt.Sprintf("GNU.sparse.size=%d", size), "GNU.sparse.numblocks=1", fmt.Sprintf("GNU.sparse.map=%d,0", size)} {
		length := len(record) + 4 // two digits, a space and a line break
		records += fmt.Sprintf("%d %s\n", length, record)
	}
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	for _, part := range [][]byte{block("records", 'x', records), block(name, '0', ""), make([]byte, 1024)} {
		_, _ = compressed.Write(part)
	}
	_ = compressed.Close()
	return out.Bytes()
}

func TestASmallArchiveCannotFillTheDisk(t *testing.T) {
	size := func(folder string) (total int64) {
		must(t, filepath.WalkDir(folder, func(_ string, entry fs.DirEntry, err error) error {
			if info, _ := entry.Info(); err == nil && entry.Type().IsRegular() {
				total += info.Size()
			}
			return err
		}))
		return total
	}
	folder := t.TempDir()
	must(t, unpack(bytes.NewReader(sparse("whole", 20<<20)), folder, &allowance{left: 64 << 20, room: func(int64) error { return nil }}))
	same(t, "a small one", size(folder), int64(20<<20))
	folder = t.TempDir()
	if err := unpack(bytes.NewReader(sparse("large", 5<<30)), folder, &allowance{left: mostUnpacked}); !errors.Is(err, errTooLarge) {
		t.Error(err)
	}
	full := errors.New("full")
	if err := unpack(bytes.NewReader(sparse("large", 1<<30)), folder, &allowance{left: mostUnpacked, room: func(needed int64) error {
		if needed < 1<<30 {
			t.Errorf("asked for room for %d bytes", needed)
		}
		return full
	}}); !errors.Is(err, full) {
		t.Error(err)
	}
	same(t, "written", size(folder), int64(0))

	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	c.agyArchive("1.1.0", sparse("antigravity", 7<<30))
	if version, err := i.Update(t.Context(), Agy); version != "1.0.0" || err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("%q %v", version, err)
	}
}
