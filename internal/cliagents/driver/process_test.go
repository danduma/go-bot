package driver_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"kami/internal/cliagents/driver"
	"kami/internal/executor"
	"kami/internal/testsupport/clifixture"
)

// shell runs a script in place of a CLI.
func shell(t *testing.T, script string) *driver.Process {
	t.Helper()
	folder := t.TempDir()
	process, err := driver.Start(driver.Environment{
		Binary: "/bin/sh", Arguments: []string{"-c"}, Programs: clifixture.Unconfined{},
		Variables: []string{"PATH=" + os.Getenv("PATH"), driver.SessionVariable + "=test-" + filepath.Base(filepath.Dir(folder)) + filepath.Base(folder)},
	}, folder, script)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Stop(nil) })
	return process
}

func within(t *testing.T, limit time.Duration, what string, run func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); run() }()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatal(what, "took too long")
	}
}

func readLine(t *testing.T, process *driver.Process) string {
	t.Helper()
	line, err := process.ReadLine()
	if err != nil {
		t.Fatalf("read %q: %v; %s", line, err, process.Stderr())
	}
	return string(line)
}

func TestLinesGoBothWays(t *testing.T) {
	process := shell(t, `while read -r line; do printf '%s\r\n' "got $line"; done; echo end`)
	for _, line := range []string{"one", `{"two":2}`} {
		if err := process.WriteLine(t.Context(), []byte(line)); err != nil {
			t.Fatal(err)
		}
		if got := readLine(t, process); got != "got "+line {
			t.Fatalf("read %q", got)
		}
	}
	if err := process.WriteLine(t.Context(), []byte("a\nb")); err == nil {
		t.Fatal("two lines were sent as one")
	}
	_ = process.CloseInput()
	if got := readLine(t, process); got != "end" {
		t.Fatalf("read %q", got)
	}
	if _, err := process.ReadLine(); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if exit := process.Exit(); exit.Code != 0 || exit.Signal != "" {
		t.Fatal(exit)
	}
	if err := process.WriteLine(t.Context(), []byte("late")); err == nil {
		t.Fatal("a line was sent to a CLI that has ended")
	}
}

func TestALineCanBeManyMegabytes(t *testing.T) {
	process := shell(t, `head -c 12000000 /dev/zero | tr '\0' x; echo; echo after`)
	if got := readLine(t, process); len(got) != 12000000 {
		t.Fatalf("read %d bytes", len(got))
	}
	if got := readLine(t, process); got != "after" {
		t.Fatalf("read %q", got)
	}
}

func TestExitKeepsTheCutLineAndTheLastErrors(t *testing.T) {
	process := shell(t, `i=0; while [ $i -lt 5000 ]; do echo "problem $i" >&2; i=$((i+1)); done; echo whole; printf '{"cut'; exit 7`)
	if got := readLine(t, process); got != "whole" {
		t.Fatalf("read %q", got)
	}
	if line, err := process.ReadLine(); !errors.Is(err, io.ErrUnexpectedEOF) || string(line) != `{"cut` {
		t.Fatalf("read %q, %v", line, err)
	}
	exit := process.Exit()
	lines := strings.Split(exit.Stderr, "\n")
	if exit.Code != 7 || len(lines) != 40 || lines[39] != "problem 4999" || !strings.Contains(exit.Error(), "code 7") {
		t.Fatalf("exit = %+v", exit)
	}
}

func TestACLIThatDoesNotReadDoesNotBlockForEver(t *testing.T) {
	process := shell(t, `sleep 60`)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	within(t, 5*time.Second, "writing", func() {
		if err := process.WriteLine(ctx, bytes.Repeat([]byte("x"), 4<<20)); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("write = %v", err)
		}
		// Half a line is in the pipe, so the next one would be read as part of it.
		if err := process.WriteLine(t.Context(), []byte("next")); err == nil {
			t.Error("a line was added to half of another")
		}
	})
}

func TestStopAsksFirst(t *testing.T) {
	process := shell(t, `trap 'echo asked; exit 0' TERM; echo ready; read -r line; echo "$line"; while :; do sleep 0.05; done`)
	readLine(t, process)
	ended := ""
	if err := process.Stop(func(ctx context.Context) error {
		defer func() { ended = readLine(t, process) }()
		return process.WriteLine(ctx, []byte("interrupted"))
	}); err != nil {
		t.Fatal(err)
	}
	if last := readLine(t, process); ended != "interrupted" || last != "asked" {
		t.Fatalf("read %q and %q", ended, last)
	}
	if exit := process.Exit(); exit.Code != 0 {
		t.Fatal(exit)
	}
	if err := process.Stop(nil); err != nil {
		t.Fatal(err)
	}
}

func TestStopEndsACLIThatIgnoresIt(t *testing.T) {
	process := shell(t, `trap '' TERM; echo ready; while :; do sleep 0.1; done`)
	readLine(t, process)
	started := time.Now()
	within(t, 20*time.Second, "stopping", func() {
		if err := process.Stop(func(ctx context.Context) error { <-ctx.Done(); <-t.Context().Done(); return nil }); err != nil {
			t.Error(err)
		}
	})
	if waited := time.Since(started); waited < 10*time.Second {
		t.Fatalf("stopped after %s, without the time to end the turn and to exit", waited)
	}
	if exit := process.Exit(); exit.Signal != "killed" {
		t.Fatal(exit)
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func gone(t *testing.T, pid int) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); alive(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("process %d is still running", pid)
		}
	}
}

func number(t *testing.T, text string) int {
	t.Helper()
	pid, err := strconv.Atoi(text)
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// A command in the background holds the CLI's output open. The end of the CLI is
// reported all the same, and Stop ends the command.
func TestCommandsLeftBehindAreStopped(t *testing.T) {
	process := shell(t, `sleep 300 & echo $!`)
	left := number(t, readLine(t, process))
	within(t, 10*time.Second, "the end of the CLI", func() {
		if _, err := process.ReadLine(); !errors.Is(err, io.EOF) {
			t.Error(err)
		}
		process.Exit()
	})
	if !alive(left) {
		t.Fatal("the command ended before the test")
	}
	if err := process.Stop(nil); err != nil {
		t.Fatal(err)
	}
	gone(t, left)
}

func TestCommandsThatLeftTheGroupAreStopped(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc, as the Host has it")
	}
	// The first is found by its environment, although its parent has ended; the
	// second has none, but is still a child of the CLI.
	process := shell(t, `sh -c 'setsid sleep 301 & echo $!'; setsid env -i /bin/sleep 302 & echo $!; read -r line`)
	marked, cleared := number(t, readLine(t, process)), number(t, readLine(t, process))
	other := shell(t, `echo ready; sleep 303`)
	readLine(t, other)
	time.Sleep(100 * time.Millisecond)
	if err := process.Stop(nil); err != nil {
		t.Fatal(err)
	}
	gone(t, marked)
	gone(t, cleared)
	if !alive(other.PID()) {
		t.Fatal("another session was stopped too")
	}
}

func TestAProgramWithoutASessionIsNotStarted(t *testing.T) {
	if _, err := driver.Start(driver.Environment{Binary: "/bin/sh", Programs: clifixture.Unconfined{}}, t.TempDir()); err == nil {
		t.Fatal("started")
	}
	if _, err := driver.Start(driver.Environment{Binary: "/does/not/exist", Programs: clifixture.Unconfined{}, Variables: []string{"KAMI_SESSION=x"}}, t.TempDir()); err == nil {
		t.Fatal("started a program that does not exist")
	}
}

func TestARecordedConversation(t *testing.T) {
	recording := filepath.Join(t.TempDir(), "recording.jsonl")
	if err := os.WriteFile(recording, []byte(`{"in":{"id":"$id","method":"hello"}}
{"after":20,"out":{"id":"$id","result":"$id is here"}}
{"exit":4}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	process, err := driver.Start(clifixture.Environment(t, recording), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := process.WriteLine(t.Context(), []byte(`{"id":"7","method":"hello"}`)); err != nil {
		t.Fatal(err)
	}
	if got := readLine(t, process); got != `{"id":"7","result":"7 is here"}` {
		t.Fatalf("read %s", got)
	}
	if exit := process.Exit(); exit.Code != 4 {
		t.Fatal(exit)
	}
	if err := process.Stop(nil); err != nil {
		t.Fatal(err)
	}
}

func TestEventsNeverBlockTheirWriter(t *testing.T) {
	events := driver.NewEvents()
	const count = 50000
	within(t, 5*time.Second, "adding events", func() {
		for index := range count {
			events.Add(driver.Event{Kind: driver.Text, Text: fmt.Sprint(index)})
		}
	})
	events.Close()
	events.Add(driver.Event{Text: "late"})
	next := 0
	for event := range events.Out() {
		if event.Text != fmt.Sprint(next) {
			t.Fatalf("event %q came at %d", event.Text, next)
		}
		next++
	}
	if next != count {
		t.Fatalf("%d of %d events arrived", next, count)
	}
	unread := driver.NewEvents()
	unread.Add(driver.Event{})
	unread.Drop()
	unread.Drop()
	for range unread.Out() {
	}
}

// The Host keeps a line until it is whole. One that never ends would take all its
// memory, and the Host would be ended for it.
func TestAVersionOnTrialCannotWriteWithoutEnd(t *testing.T) {
	for name, script := range map[string]string{"one line": "exec cat /dev/zero", "many lines": "exec yes"} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			env := driver.Environment{Binary: "/bin/sh", Arguments: []string{"-c", script}, Files: folder, Programs: clifixture.Unconfined{}, Access: executor.Access{Trial: &executor.Trial{}},
				Variables: []string{"PATH=/usr/bin:/bin", driver.SessionVariable + "=flood-" + filepath.Base(filepath.Dir(folder))}}
			within(t, 20*time.Second, "a check of a CLI that writes without end", func() {
				var exit driver.Exit
				if err := driver.CheckCodex(t.Context(), env); !errors.As(err, &exit) || !strings.Contains(exit.Limit, "wrote more than 16 MB") {
					t.Errorf("%.300v", err)
				}
			})
		})
	}
}
