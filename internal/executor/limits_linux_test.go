//go:build linux

package executor

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// started runs a program that says something and then waits, and returns what it said.
func (b bounds) started(access Access, path string, arguments ...string) (*Program, string) {
	b.t.Helper()
	program, err := confinedProgram(access, []string{"PATH=" + os.Getenv("PATH")}, path, arguments...)
	if err != nil {
		b.t.Fatal(err)
	}
	program.Dir = b.mine
	output, write, err := os.Pipe()
	if err != nil {
		b.t.Fatal(err)
	}
	var failure strings.Builder
	program.Stdout, program.Stderr = write, &failure
	program.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	if err := program.Start(); err != nil {
		b.t.Fatal(err)
	}
	_ = write.Close()
	b.t.Cleanup(func() {
		_ = unix.Kill(-program.Process.Pid, unix.SIGKILL)
		_ = program.Wait()
		_ = output.Close()
	})
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil {
		b.t.Fatalf("%v: %s", err, failure.String())
	}
	return program, strings.TrimSpace(line)
}

// Everybody in the container draws on one supply of process numbers. When a
// channel's task takes all it can get, the Host and the owner must still have some.
func TestAChannelCannotUseUpTheProcesses(t *testing.T) {
	b := newBounds(t)
	b.allowed(b.channel(), "true")
	_, line := b.started(b.channel(), "/usr/bin/python3", "-c", `
import os, signal, time
count = 0
while count < 3000:
    try:
        child = os.fork()
    except OSError:
        break
    if child == 0:
        signal.pause()
    count += 1
print(count, flush=True)
time.sleep(600)`)
	count, err := strconv.Atoi(line)
	if err != nil || count < SharedProcesses/2 || count >= SharedProcesses {
		t.Errorf("a channel's task started %s processes, the limit is %d", line, SharedProcesses)
	}
	for range 50 {
		if output, err := exec.Command("/bin/true").CombinedOutput(); err != nil {
			t.Fatalf("the Host cannot start a program: %v %s", err, output)
		}
	}
	b.allowed(b.owner(), "true | true | true")
	// The kernel looks at the number before it adds the program that is starting, so
	// one more gets in. After that a task of a channel says what is wrong.
	for range 2 {
		var program *Program
		if program, err = confinedProgram(b.channel(), nil, "/bin/sleep", "600"); err != nil {
			t.Fatal(err)
		}
		if err = program.Start(); err != nil {
			break
		}
		defer func() { _ = program.Process.Kill(); _ = program.Wait() }()
	}
	if err == nil || !strings.Contains(err.Error(), "too many processes") {
		t.Errorf("programs started beyond the limit: %v", err)
	}
}

func TestAChannelCannotRaiseItsLimit(t *testing.T) {
	b := newBounds(t)
	b.allowed(b.channel(), "test $(bash -c 'ulimit -Hu') = "+strconv.Itoa(SharedProcesses), "test $(bash -c 'ulimit -Su') = "+strconv.Itoa(SharedProcesses), "bash -c 'ulimit -u 100'")
	b.refused(b.channel(), "bash -c 'ulimit -Hu "+strconv.Itoa(SharedProcesses+1)+"'", "bash -c 'ulimit -Hu unlimited'", "prlimit --pid $$ --nproc=5000",
		"python3 -c 'import resource; resource.setrlimit(resource.RLIMIT_NPROC, (5000, 5000))'")
}

// When memory runs out, the kernel ends the process with the most points. A worker
// has more than the Host whatever their sizes, and cannot give them back.
func TestWorkersEndBeforeTheHost(t *testing.T) {
	b := newBounds(t)
	for name, access := range map[string]Access{"owner": b.owner(), "channel": b.channel()} {
		program, line := b.started(access, "/bin/bash", "-c", "sleep 600 & echo $!; wait")
		for _, pid := range []string{strconv.Itoa(program.Process.Pid), line} {
			if score, err := os.ReadFile("/proc/" + pid + "/oom_score_adj"); err != nil || strings.TrimSpace(string(score)) != "1000" {
				t.Errorf("%s: oom_score_adj is %s %v", name, score, err)
			}
		}
		b.refused(access, "echo 0 > /proc/self/oom_score_adj", "echo 0 > /proc/$$/oom_score_adj", "echo 0 > /proc/self/oom_adj", "choom -n 0 -p $$")
	}
	if own, err := os.ReadFile("/proc/self/oom_score_adj"); err != nil || strings.TrimSpace(string(own)) != "0" {
		t.Errorf("the Host's own is %s %v", own, err)
	}
}

// A lock belongs to the open file, so a worker that inherited it would hold it for
// as long as it lives, and the next Host could not open its data.
func TestWorkersInheritNothingOpen(t *testing.T) {
	b := newBounds(t)
	for name, access := range map[string]Access{"owner": b.owner(), "channel": b.channel()} {
		path := filepath.Join(b.root, ".dsh", "host.lock")
		// The worst case: whoever opened these forgot to keep them from children.
		lock, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if err := unix.Flock(lock, unix.LOCK_EX|unix.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		socket, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		high, err := unix.FcntlInt(uintptr(lock), unix.F_DUPFD, 700)
		if err != nil {
			t.Fatal(err)
		}
		program, _ := b.started(access, "/bin/bash", "-c", "sleep 600 & echo ready; wait")
		folder := "/proc/" + strconv.Itoa(program.Process.Pid) + "/fd"
		entries, err := os.ReadDir(folder)
		if err != nil || len(entries) < 3 {
			t.Fatalf("%v %v", entries, err)
		}
		for _, entry := range entries {
			target, _ := os.Readlink(filepath.Join(folder, entry.Name()))
			number, _ := strconv.Atoi(entry.Name())
			own := false
			for _, file := range selfFiles {
				own = own || target == "/proc/"+strconv.Itoa(program.Process.Pid)+"/"+file
			}
			if number > 2 && !own && target != "" {
				t.Errorf("%s: the worker inherited %d, %s", name, number, target)
			}
		}
		_ = errors.Join(unix.Close(lock), unix.Close(high), unix.Close(socket))
		again, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := unix.Flock(int(again.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			t.Errorf("%s: a worker holds the Host's lock: %v", name, err)
		}
		_ = again.Close()
	}
}
