package cliagents

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestLateCompletionKeepsTheNewerSuccessfulVersion(t *testing.T) {
	for _, completeLate := range []bool{false, true} {
		t.Run(fmt.Sprintf("newer_success_after_third=%t", completeLate), func(t *testing.T) {
			c := newComputer(t)
			c.agy("1.0.0", goodAgy)
			i := c.open()
			c.install(i, Agy, "1.0.0")
			old, err := i.Use(Agy)
			must(t, err)
			defer old.Done()
			c.agy("1.1.0", goodAgy)
			c.update(i, Agy, "1.1.0")
			newer, err := i.Use(Agy)
			must(t, err)
			defer newer.Done()
			if !completeLate {
				must(t, newer.Completed())
			}
			c.agy("1.2.0", goodAgy)
			c.update(i, Agy, "1.2.0")
			if completeLate {
				must(t, newer.Completed())
			}
			must(t, old.Completed())
			same(t, "successful version", c.installed(i, Agy).Worked, "1.1.0")
			old.Done()
			newer.Done()
			i.working.Wait()
			c.agy("1.3.0", goodAgy)
			c.update(i, Agy, "1.3.0")
			same(t, "versions on disk", c.versions(Agy), []string{"1.1.0", "1.2.0", "1.3.0"})
			version, err := i.Hold(Agy, "1.3.0")
			must(t, err)
			same(t, "rollback", version, "1.1.0")
		})
	}
}

// A version is held while a process still runs from it, and that process then completes
// its run. The version that Kami went back to must stay the one to go back to.
func TestAHeldVersionDoesNotReplaceTheOneThatWorked(t *testing.T) {
	for _, heldHadWorked := range []bool{false, true} {
		t.Run(fmt.Sprintf("held_had_worked=%t", heldHadWorked), func(t *testing.T) {
			c := newComputer(t)
			c.agy("1.0.0", goodAgy)
			i := c.open()
			c.install(i, Agy, "1.0.0")
			good, err := i.Use(Agy)
			must(t, err)
			defer good.Done()
			must(t, good.Completed())
			c.agy("1.1.0", goodAgy)
			c.update(i, Agy, "1.1.0")
			bad, err := i.Use(Agy)
			must(t, err)
			defer bad.Done()
			if heldHadWorked {
				must(t, bad.Completed())
			}
			version, err := i.Hold(Agy, "1.1.0")
			must(t, err)
			same(t, "rollback", version, "1.0.0")
			if !heldHadWorked {
				must(t, bad.Completed())
			}
			c.agy("1.2.0", goodAgy)
			c.update(i, Agy, "1.2.0")
			if heldHadWorked {
				must(t, good.Completed()) // proves itself after the next update
			}
			same(t, "successful version", c.installed(i, Agy).Worked, "1.0.0")
			good.Done()
			bad.Done()
			i.working.Wait()
			c.agy("1.3.0", goodAgy)
			c.update(i, Agy, "1.3.0")
			same(t, "versions on disk", c.versions(Agy), []string{"1.0.0", "1.2.0", "1.3.0"})
			version, err = i.Hold(Agy, "1.3.0")
			must(t, err)
			same(t, "second rollback", version, "1.0.0")
		})
	}
}

func TestATaskStartsWhileAnOldVersionIsDeleted(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	old, err := i.Use(Agy)
	must(t, err)
	defer old.Done()
	for _, version := range []string{"1.1.0", "1.2.0"} {
		c.agy(version, goodAgy)
		c.update(i, Agy, version)
	}
	folder := c.folders.Install(Agy, "1.0.0")
	for n := range 10000 { // takes much longer to delete than a task to start
		must(t, os.WriteFile(filepath.Join(folder, fmt.Sprint("file-", n)), nil, 0o600))
	}
	old.Done()
	for exists(folder) {
		time.Sleep(time.Millisecond)
	}
	begun := time.Now()
	use, err := i.Use(Agy)
	must(t, err)
	defer use.Done()
	t.Logf("the task waited %s", time.Since(begun))
	left, err := filepath.Glob(c.folders.staging(string(Agy), "gone", "*"))
	must(t, err)
	if len(left) == 0 {
		t.Error("the task waited until the old version was deleted")
	}
	i.working.Wait()
	same(t, "versions on disk", c.versions(Agy), []string{"1.1.0", "1.2.0"})
}

func TestAnotherInstallerKeepsALeasedVersion(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	first := c.open()
	c.install(first, Agy, "1.0.0")
	use, err := first.Use(Agy)
	must(t, err)
	defer use.Done()
	second := c.open() // separately opened Store, same on-disk installation
	for _, version := range []string{"1.1.0", "1.2.0", "1.3.0"} {
		c.agy(version, goodAgy)
		c.update(second, Agy, version)
	}
	same(t, "leased version still starts", c.says(first, Agy, use.Version), "1.0.0")
	same(t, "versions during lease", c.versions(Agy), []string{"1.0.0", "1.2.0", "1.3.0"})
	use.Done()
	first.working.Wait()
	c.update(second, Agy, "1.3.0")
	same(t, "versions after lease", c.versions(Agy), []string{"1.2.0", "1.3.0"})
}

// A replacing Host can be a different process, and a killed Host cannot call Done.
func TestVersionLeaseProcess(t *testing.T) {
	root := os.Getenv("KAMI_TEST_VERSION_LEASE")
	if root == "" {
		return
	}
	folders := Folders{Root: root}
	store, err := OpenStore(folders.State())
	must(t, err)
	i, err := OpenInstalls(t.Context(), InstallOptions{Folders: folders, Store: store})
	must(t, err)
	defer i.Close()
	use, err := i.Use(Agy)
	must(t, err)
	defer use.Done()
	fmt.Println(use.Version)
	var signal [1]byte
	_, _ = os.Stdin.Read(signal[:])
}

func TestAnotherHostKeepsALeaseUntilItsProcessExits(t *testing.T) {
	c := newComputer(t)
	c.agy("1.0.0", goodAgy)
	i := c.open()
	c.install(i, Agy, "1.0.0")
	executable, err := os.Executable()
	must(t, err)
	child := exec.Command(executable, "-test.run=^TestVersionLeaseProcess$")
	child.Env = append(os.Environ(), "KAMI_TEST_VERSION_LEASE="+c.root)
	output, err := child.StdoutPipe()
	must(t, err)
	input, err := child.StdinPipe()
	must(t, err)
	must(t, child.Start())
	defer func() { _ = input.Close(); _ = child.Process.Kill(); _ = child.Wait() }()
	line, err := bufio.NewReader(output).ReadString('\n')
	must(t, err)
	same(t, "leased version", line, "1.0.0\n")
	for _, version := range []string{"1.1.0", "1.2.0", "1.3.0"} {
		c.agy(version, goodAgy)
		c.update(i, Agy, version)
	}
	same(t, "version leased by other Host", c.says(i, Agy, "1.0.0"), "1.0.0")
	must(t, child.Process.Kill())
	if err := child.Wait(); err == nil {
		t.Fatal("child was not killed")
	}
	c.update(i, Agy, "1.3.0")
	same(t, "versions after Host exits", c.versions(Agy), []string{"1.2.0", "1.3.0"})
}
