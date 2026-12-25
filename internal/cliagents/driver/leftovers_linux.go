package driver

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// processes lists every process with its parent. Those that have ended and only
// wait to be collected are left out.
func processes() map[int]int {
	parents := map[int]int{}
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil {
			continue
		}
		// The name before the last bracket can contain anything.
		fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
		if len(fields) < 2 || fields[0] == "Z" || fields[0] == "X" {
			continue
		}
		parents[pid], _ = strconv.Atoi(fields[1])
	}
	return parents
}

// descendants holds on to every process below pid, so that a number that is used
// again later cannot be mistaken for it.
func descendants(pid int) []*os.Process {
	parents := processes()
	var out []*os.Process
	for child := range parents {
		for ancestor := parents[child]; ancestor > 1; ancestor = parents[ancestor] {
			if ancestor == pid {
				if process, err := os.FindProcess(child); err == nil {
					out = append(out, process)
				}
				break
			}
		}
	}
	return out
}

// stopSession ends the given processes and every process of the session. It
// looks again until it finds none, because one may be starting another. The groups
// find a process that has changed its environment, or that runs as another user and
// so does not show it. The variable finds one that was started without bounds.
func stopSession(session string, groups []int, family []*os.Process) error {
	for _, process := range family {
		_ = process.Kill()
		_ = process.Release()
	}
	marker := []byte(SessionVariable + "=" + session)
	deadline := time.Now().Add(stopGrace)
	for {
		var found []int
		for pid := range processes() {
			process, err := os.FindProcess(pid)
			if err != nil {
				continue
			}
			environment, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
			status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
			if containsVariable(environment, marker) || inGroups(status, groups) {
				found = append(found, pid)
				if err := process.Signal(syscall.SIGKILL); errors.Is(err, os.ErrProcessDone) {
					found = found[:len(found)-1]
				}
			}
			_ = process.Release()
		}
		if len(found) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("processes %v of the session could not be stopped", found)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func containsVariable(environment, marker []byte) bool {
	for entry := range bytes.SplitSeq(environment, []byte{0}) {
		if bytes.Equal(entry, marker) {
			return true
		}
	}
	return false
}

// inGroups reports whether a process is in all of the groups, and there are any.
func inGroups(status []byte, groups []int) bool {
	_, rest, _ := bytes.Cut(status, []byte("\nGroups:"))
	line, _, _ := bytes.Cut(rest, []byte("\n"))
	held := strings.Fields(string(line))
	return len(groups) > 0 && !slices.ContainsFunc(groups, func(group int) bool { return !slices.Contains(held, strconv.Itoa(group)) })
}
