package cliagents

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/executor"
	"kami/internal/testsupport/clifixture"
)

const (
	updaterVariable  = "KAMI_TEST_UPDATER" // the data folder
	registryVariable = "KAMI_TEST_REGISTRY"
	cliVariable      = "KAMI_TEST_CLI"
	// With it, a version is tried again at once after a crash.
	impatientVariable = "KAMI_TEST_IMPATIENT"
)

// beUpdater is a Host that starts and updates one CLI.
func beUpdater(root string) {
	folders := Folders{root}
	store, err := OpenStore(folders.State())
	if err == nil {
		var programs driver.Programs = clifixture.Unconfined{}
		if builder, err := executor.NewVerifiedBuilder("container"); err == nil {
			programs = builder
		}
		address := os.Getenv(registryVariable)
		var i *Installs
		if i, err = OpenInstalls(context.Background(), InstallOptions{Folders: folders, Store: store, Programs: programs, Client: clifixture.ClientOf(address)}); err == nil {
			i.timing.room = 1
			if os.Getenv(impatientVariable) != "" {
				i.timing.crash = 0
			}
			_, err = i.Update(context.Background(), CLI(os.Getenv(cliVariable)))
			i.Close()
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// killAll ends a process and everything below it at once, as a power failure does.
func killAll(t *testing.T, pid int) {
	t.Helper()
	_ = syscall.Kill(pid, syscall.SIGSTOP) // so that it starts nothing new
	output, err := exec.Command("ps", "-A", "-o", "pid=,ppid=").Output()
	must(t, err)
	below := map[int]bool{pid: true}
	for grew := true; grew; {
		grew = false
		for line := range strings.Lines(string(output)) {
			var child, parent int
			if _, err := fmt.Sscan(line, &child, &parent); err == nil && below[parent] && !below[child] {
				below[child], grew = true, true
			}
		}
	}
	for each := range below {
		_ = syscall.Kill(each, syscall.SIGKILL)
	}
}

// waits checks that a version during which the Host ended is not tried now.
func (c *computer) waits(i *Installs, cli CLI, inUse string) {
	c.t.Helper()
	before := c.registry.Downloads()
	if got, err := i.Update(c.t.Context(), cli); got != inUse || err == nil || !strings.Contains(err.Error(), "tries again in") {
		c.t.Errorf("%q %v", got, err)
	}
	same(c.t, "downloads", c.registry.Downloads(), before)
}

// The Host ends at any moment of an update. Whatever is in use afterwards works, and
// the next start finishes the update.
func TestPowerLoss(t *testing.T) {
	both(t, func(t *testing.T, c *computer, cli CLI, publish func(string, string), good string) {
		publish("1.0.0", good)
		i := c.open()
		c.install(i, cli, "1.0.0")
		i.Close()
		executable, err := os.Executable()
		must(t, err)
		update := func() *exec.Cmd {
			command := exec.Command(executable)
			command.Env = append(os.Environ(), updaterVariable+"="+c.root, registryVariable+"="+c.registry.URL, cliVariable+"="+string(cli))
			must(t, command.Start())
			return command
		}
		// How long a whole update takes here.
		publish("1.0.1", good)
		began := time.Now()
		must(t, update().Wait())
		whole := time.Since(began)
		last := "1.0.1"
		interrupted := 0
		for number := range 24 {
			version := fmt.Sprintf("1.1.%d", number)
			publish(version, good)
			command := update()
			time.Sleep(time.Duration(rand.Int64N(int64(whole))))
			killAll(t, command.Process.Pid)
			if command.Wait() != nil {
				interrupted++
			}
			i := c.open()
			now := c.installed(i, cli).Version
			if now != last && now != version {
				t.Fatalf("version %q is in use, want %s or %s", now, last, version)
			}
			c.using(i, cli, now)
			if trial := c.installed(i, cli).Trial; trial != nil && !slices.Contains(c.versions(cli), version) {
				c.waits(i, cli, last)
				i.timing.crash = 0
			}
			c.update(i, cli, version)
			c.using(i, cli, version)
			i.Close()
			last = version
		}
		if interrupted < 8 {
			t.Errorf("only %d updates were interrupted", interrupted)
		}
		if versions := c.versions(cli); len(versions) != 2 {
			t.Errorf("versions on disk: %v", versions)
		}
	})
}
