//go:build linux

package executor

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// tried runs a program on trial until it ends, and returns why it was ended.
func (b bounds) tried(access Access, script string) (output string, exceeded string) {
	b.t.Helper()
	program, err := confinedProgram(access, []string{"PATH=/usr/bin:/bin"}, "/usr/bin/python3", "-c", script)
	if err != nil {
		b.t.Fatal(err)
	}
	program.Dir = b.mine
	program.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	var said strings.Builder
	program.Stdout, program.Stderr, program.WaitDelay = &said, &said, 2*time.Second
	if err := program.Start(); err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = unix.Kill(-program.Process.Pid, unix.SIGKILL) }()
	_ = program.Wait()
	return strings.TrimSpace(said.String()), program.Exceeded()
}

func (b bounds) trial(access Access, limits Trial) Access {
	access.Groups, access.Trial = []int{23456, 34567}, &limits
	return access
}

var roomy = Trial{Processes: 40, Memory: 1 << 30}

// A new version can fork without end, also as root, whom the kernel does not count.
// The Host must be able to start programs and threads all the while.
func TestAProgramOnTrialCannotUseUpTheProcesses(t *testing.T) {
	b := newBounds(t)
	for name, access := range map[string]Access{"owner": b.owner(), "channel": b.channel()} {
		most, done := 0, make(chan struct{})
		stop := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stop:
					return
				default:
				}
				usage := usageOf([]int{23456, 34567})
				most = max(most, usage.processes)
				if err := exec.Command("/bin/true").Run(); err != nil {
					t.Errorf("%s: the Host cannot start a program: %v", name, err)
				}
			}
		}()
		_, exceeded := b.tried(b.trial(access, roomy), `
import os, time
while True:
    try: os.fork()
    except OSError: pass`)
		if !strings.Contains(exceeded, "40 processes") {
			t.Errorf("%s: ended because of %q", name, exceeded)
		}
		for end := time.Now().Add(3 * time.Second); usageOf([]int{23456, 34567}).processes > 0; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: processes are left", name)
			}
		}
		close(stop)
		<-done
		if most > roomy.Processes {
			t.Errorf("%s: it had %d processes at once", name, most)
		}
	}
}

// Many one after the other are ordinary work, and threads count like processes.
func TestAProgramOnTrialMayStartMany(t *testing.T) {
	b := newBounds(t)
	for name, access := range map[string]Access{"owner": b.owner(), "channel": b.channel()} {
		output, exceeded := b.tried(b.trial(access, roomy), `
import subprocess, threading
for k in range(200): subprocess.run(["/bin/true"], check=True)
ts = [threading.Thread(target=lambda: subprocess.run(["/bin/true"], check=True)) for k in range(12)]
for t in ts: t.start()
for t in ts: t.join()
print("finished")`)
		if output != "finished" || exceeded != "" {
			t.Errorf("%s: %s %s", name, output, exceeded)
		}
		output, exceeded = b.tried(b.trial(access, roomy), `
import threading, time
try:
    for k in range(100): threading.Thread(target=lambda: time.sleep(5)).start()
except RuntimeError: pass
time.sleep(5)`)
		if !strings.Contains(exceeded, "40 processes") {
			t.Errorf("%s: 100 threads: %s %q", name, output, exceeded)
		}
	}
}

func TestAProgramOnTrialCannotUseUpTheMemory(t *testing.T) {
	b := newBounds(t)
	limits := Trial{Processes: 40, Memory: 200 << 20}
	for name, access := range map[string]Access{"owner": b.owner(), "channel": b.channel()} {
		began := time.Now()
		_, exceeded := b.tried(b.trial(access, limits), `
import os, time
for k in range(3): os.fork()   # eight processes, each of them within the limit
parts = []
while len(parts) < 10: parts.append(b"x" * (10 << 20)); time.sleep(0.02)
time.sleep(20)`)
		if !strings.Contains(exceeded, "200 MB of memory") || time.Since(began) > 10*time.Second {
			t.Errorf("%s: ended because of %q after %s", name, exceeded, time.Since(began))
		}
	}
}

// The disk also holds the owner's data.
func TestAProgramOnTrialLeavesRoomOnTheDisk(t *testing.T) {
	b := newBounds(t)
	var disk unix.Statfs_t
	if err := unix.Statfs(b.mine, &disk); err != nil {
		t.Fatal(err)
	}
	limits := roomy
	limits.Room = disk.Bavail*uint64(disk.Bsize) - 100<<20
	_, exceeded := b.tried(b.trial(b.channel(), limits), `
import time
with open("filler", "wb") as f:
    for k in range(400): f.write(b"x" * (1 << 20)); f.flush(); time.sleep(0.005)
time.sleep(10)`)
	if !strings.Contains(exceeded, "disk") {
		t.Errorf("ended because of %q", exceeded)
	}
}

// Channels can be at their limit when a new version is tried. That must say nothing
// about the version.
func TestATrialHasRoomBesideCrowdedChannels(t *testing.T) {
	b := newBounds(t)
	crowd := `
import os, signal, time
while True:
    try:
        if os.fork() == 0: signal.pause()
    except OSError: break
print("full", flush=True)
time.sleep(600)`
	b.started(b.channel(), "/usr/bin/python3", "-c", crowd)
	script := `
import subprocess, threading, time
ts = [threading.Thread(target=lambda: time.sleep(1)) for k in range(30)]
for t in ts: t.start()
for t in ts: t.join()
print("finished")`
	if output, exceeded := b.tried(b.trial(b.channel(), roomy), script); output != "finished" || exceeded != "" {
		t.Errorf("%s %s", output, exceeded)
	}
	if output, _ := b.tried(b.channel(), script); output == "finished" {
		t.Error("the channels were not at their limit")
	}
}

// Files that it leaves in shared memory can be told from those of the owner's tasks.
func TestWhatATrialLeavesInSharedMemory(t *testing.T) {
	b := newBounds(t)
	access := b.trial(b.owner(), roomy)
	b.t.Cleanup(func() { _ = access.CleanSharedMemory() })
	mark := strconv.Itoa(unix.Getpid())
	b.allowed(b.owner(), "echo mine > /dev/shm/kept-"+mark)
	t.Cleanup(func() { _ = unix.Unlink("/dev/shm/kept-" + mark) })
	if output, _ := b.tried(access, `
import os
os.makedirs("/dev/shm/left-`+mark+`/below"); open("/dev/shm/left-`+mark+`/below/file", "w").write("x"); open("/dev/shm/left-`+mark+`-2", "w").write("x")`); output != "" {
		t.Fatal(output)
	}
	if err := access.CleanSharedMemory(); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	for _, name := range []string{"left-" + mark, "left-" + mark + "-2"} {
		if err := unix.Lstat("/dev/shm/"+name, &stat); err != unix.ENOENT {
			t.Errorf("%s is still there: %v", name, err)
		}
	}
	if err := unix.Lstat("/dev/shm/kept-"+mark, &stat); err != nil {
		t.Errorf("a file of another task is gone: %v", err)
	}
}

// The Host comes first, then the owner, then other people.
func TestWorkersGiveWay(t *testing.T) {
	b := newBounds(t)
	for want, access := range map[string]Access{"5": b.owner(), "19": b.channel()} {
		if _, line := b.started(access, "/bin/bash", "-c", "nice; sleep 600"); line != want {
			t.Errorf("nice %s, want %s", line, want)
		}
		b.refused(access, "renice -n 0 -p $$", "python3 -c 'import os; os.setpriority(os.PRIO_PROCESS, 0, 0)'")
	}
	if own, err := unix.Getpriority(unix.PRIO_PROCESS, 0); err != nil || own != 20 { // 20 minus nice
		t.Errorf("the Host's own is %d %v", own, err)
	}
}

// Some container runtimes use the kernel's only listener themselves. The Host then
// finds out a little later.
func TestATrialWithoutTheKernelsHelp(t *testing.T) {
	b := newBounds(t)
	access := b.owner()
	access.Groups = []int{23456, 34567}
	program, _ := b.started(access, "/usr/bin/python3", "-c", `
import os, signal
print("ready", flush=True)
for k in range(60):
    if os.fork() == 0: signal.pause()
signal.pause()`)
	s := &supervisor{groups: access.Groups, limits: roomy, folder: b.mine}
	s.look() // returns after the last process
	_ = program.Wait()
	if !strings.Contains(s.exceeded(), "40 processes") {
		t.Errorf("ended because of %q", s.exceeded())
	}
}
