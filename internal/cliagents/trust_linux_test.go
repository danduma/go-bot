package cliagents

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/executor"
)

// Everything that one program can use up, by a version that is tried as root first.
func TestABadVersionCannotUseUpTheComputer(t *testing.T) {
	c := newComputer(t)
	if !c.real {
		t.Skip("needs the Host image")
	}
	c.agy("1.0.0", goodAgy)
	c.codex("1.0.0", goodCodex)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	c.install(i, Codex, "1.0.0")
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { // what the Host does all the time
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				if err := exec.Command("/bin/true").Run(); err != nil {
					t.Errorf("the Host cannot start a program: %v", err)
				}
			}
		}
	}()
	forks := "f() { f | f & }; while :; do f; done"
	memory := `exec /usr/bin/python3 -c 'import time
parts = []
while True: parts.append(b"x" * (50 << 20)); time.sleep(0.05)'`
	tooMany := fmt.Sprintf("more than %d processes", onTrial.Processes)
	version := 0
	for _, bad := range []struct{ name, talk, reason string }{
		{"processes", forks, tooMany},
		{"processes as another user", "if [ $(id -u) != 0 ]; then " + forks + "; fi\n" + goodCodex, tooMany},
		{"memory", memory, "MB of memory"},
	} {
		version++
		number := "1." + string(rune('0'+version)) + ".0"
		c.codex(number, bad.talk)
		began := time.Now()
		if got, err := i.Update(t.Context(), Codex); got != "1.0.0" || err == nil || !strings.Contains(err.Error(), bad.reason) {
			t.Errorf("%s: %q %v", bad.name, got, err)
		}
		if took := time.Since(began); took > 40*time.Second {
			t.Errorf("%s: it took %s", bad.name, took)
		}
	}
	close(stop)
	<-done
	same(t, "held", c.installed(i, Codex).Held, []string{"1.1.0", "1.2.0", "1.3.0"})

	must(t, os.WriteFile("/dev/shm/kami-kept", nil, 0o600))
	t.Cleanup(func() { _ = os.Remove("/dev/shm/kami-kept") })
	c.agy("1.1.0", "mkdir /dev/shm/kami-left && echo x > /dev/shm/kami-left/file\n"+goodAgy)
	c.update(i, Agy, "1.1.0")
	if _, err := os.Lstat("/dev/shm/kami-left"); err == nil {
		t.Error("a check left files in /dev/shm")
	}
	if _, err := os.Lstat("/dev/shm/kami-kept"); err != nil {
		t.Error(err)
	}
}

// Channels can have all the processes they may have while an update is tried.
func TestAnUpdateWhileChannelsAreCrowded(t *testing.T) {
	c := newComputer(t)
	if !c.real {
		t.Skip("needs the Host image")
	}
	// It needs a number of processes, as the real ones do.
	talk := "for k in $(seq 40); do sleep 1 & done; wait\n" + goodCodex
	c.codex("1.0.0", talk)
	i := c.open()
	c.install(i, Codex, "1.0.0")

	work := c.root + "/workspaces/channels/c1"
	must(t, os.MkdirAll(work, 0o755))
	crowd := i.bounded("/usr/bin/python3", work, c.folders.Install(Codex, "1.0.0"), false)
	crowd.Access.Trial = nil
	p, err := driver.Start(crowd, work, "-c", `
import os, signal, time
while True:
    try:
        if os.fork() == 0: signal.pause()
    except OSError: break
print("full", flush=True)
time.sleep(600)`)
	must(t, err)
	defer func() { must(t, p.Stop(nil)) }()
	if line, err := p.ReadLine(); err != nil || string(line) != "full" {
		t.Fatalf("%s %v", line, err)
	}
	for range 2 { // One more gets in, see executor.
		_, err = driver.Start(crowd, work, "-c", "import time; time.sleep(600)")
	}
	if err == nil || !strings.Contains(err.Error(), "too many processes") {
		t.Fatalf("the limit of %d is not reached: %v", executor.SharedProcesses, err)
	}
	c.codex("1.1.0", talk)
	c.update(i, Codex, "1.1.0")
	c.codex("1.2.0", "exit 3")
	if version, err := i.Update(t.Context(), Codex); version != "1.1.0" || err == nil {
		t.Errorf("%q %v", version, err)
	}
	same(t, "held", c.installed(i, Codex).Held, []string{"1.2.0"})
}
