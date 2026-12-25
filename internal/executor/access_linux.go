//go:build linux

package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// systemFolders are what a program needs in order to run. They hold nothing of
// the owner's, and no task may change them: the Host runs programs from there.
var systemFolders = []string{"/bin", "/etc", "/lib", "/lib32", "/lib64", "/libx32", "/opt", "/sbin", "/sys", "/usr", "/var"}

// kernelFolders are never opened as a whole. /proc/net names the sockets of other
// sessions, and /proc/<pid>/cmdline shows what their commands were given.
var kernelFolders = []string{"/dev", "/proc"}

// sharedFolders hold sockets, secrets and temporary files of every session.
var sharedFolders = []string{"/run", "/tmp"}

// machineFiles describe the computer, not the processes on it.
var machineFiles = []string{
	"/proc/cgroups", "/proc/cpuinfo", "/proc/devices", "/proc/diskstats", "/proc/filesystems", "/proc/loadavg",
	"/proc/meminfo", "/proc/stat", "/proc/swaps", "/proc/sys", "/proc/uptime", "/proc/version", "/proc/vmstat",
}

// selfFiles are what a runtime reads about its own process when it starts; Bun
// aborts without them. Only the first process gets them, since a rule names one
// process. /proc makes such files up on demand and may forget them, and the rule
// with them, unless somebody holds them open.
var selfFiles = []string{"cgroup", "cmdline", "maps", "stat", "statm", "status"}

// Program prepares a program that can reach only what access lists. It gets
// exactly the given environment: nothing of the Host's is inherited.
func (b Builder) Program(access Access, environment []string, path string, arguments ...string) (*Program, error) {
	if b.verifiedMode != b.RuntimeMode {
		if err := VerifyHostRuntime(b.RuntimeMode); err != nil {
			return nil, err
		}
	}
	return confinedProgram(access, environment, path, arguments...)
}

func confinedProgram(access Access, environment []string, path string, arguments ...string) (*Program, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("a confined program needs an absolute path")
	}
	cmd, err := sandboxRun(context.Background(), "program", confinement{Access: access}, append([]string{path}, arguments...)...)
	if err != nil {
		return nil, err
	}
	// An empty list still means an empty environment; nil would mean the Host's.
	cmd.Env = append([]string{}, environment...)
	setup, report, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	program := &Program{Cmd: cmd, setup: setup, report: report}
	cmd.ExtraFiles = []*os.File{report}
	if access.Trial != nil {
		if program.trial, err = newSupervisor(access); err != nil {
			program.Discard()
			return nil, err
		}
		cmd.ExtraFiles = append(cmd.ExtraFiles, program.trial.theirs)
	}
	return program, nil
}

// SandboxSupport reports why confined programs cannot run on this computer.
func SandboxSupport() error {
	if _, err := landlockVersion(); err != nil {
		return sandboxUnavailable(err.Error())
	}
	return nil
}

func sandboxRun(ctx context.Context, action string, limits confinement, arguments ...string) (*exec.Cmd, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(limits)
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, executable, append([]string{sandboxRunner, action, string(encoded)}, arguments...)...), nil
}

// rule opens one path and what lies below it.
type rule struct {
	path   string
	access uint64
	folder bool
	found  bool // listed from a folder, so it may be gone by now
	keep   bool // the program holds it open, see selfFiles
}

// rules turns the lists into kernel rules. It runs in the new process, so that
// they describe the folders as they are when the program starts.
func (a Access) rules(rights uint64) ([]rule, error) {
	mounts, err := readMounts()
	if err != nil {
		return nil, err
	}
	hidden := mounts.placesOf(a.Hidden)
	shared := mounts.placesOf(sharedFolders)
	fixed := mounts.placesOf(append(slices.Clone(kernelFolders), systemFolders...))
	change := writable(rights)

	var out []rule
	for _, path := range a.Own {
		out = append(out, rule{path: path, access: change, folder: true})
	}
	for _, path := range append(slices.Clone(a.Write), a.Look...) {
		places := mounts.places(path)
		if overlap(places, hidden) || overlap(places, fixed) || covers(places, shared) {
			return nil, fmt.Errorf("a task cannot be given %s, because it holds Kami's own data or the system", path)
		}
		access := change
		if slices.Contains(a.Look, path) {
			access = landlockRead
		}
		out = append(out, rule{path: path, access: access, folder: true})
	}
	for _, path := range a.Read {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		out = append(out, readRule(path, info.IsDir()))
	}

	if connect := rights & unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX; connect != 0 {
		for _, path := range a.Connect {
			out = append(out, rule{path: path, access: connect, folder: true})
		}
	}

	roots := systemFolders
	if a.Owner {
		roots = []string{"/"}
	}
	closed := slices.Concat(hidden, shared, mounts.placesOf(kernelFolders))
	for _, root := range roots {
		out = append(out, mounts.around(root, closed)...)
	}
	for _, path := range machineFiles {
		if info, err := os.Lstat(path); err == nil {
			out = append(out, readRule(path, info.IsDir()))
		}
	}
	for _, name := range selfFiles {
		own := readRule(fmt.Sprintf("/proc/%d/%s", os.Getpid(), name), false)
		own.keep = true
		out = append(out, own)
	}
	if a.Owner {
		// Terminals and shared memory belong to every task of the owner alike.
		for _, path := range []string{"/dev/pts", "/dev/shm"} {
			if _, err := os.Lstat(path); err == nil {
				out = append(out, rule{path: path, access: landlockRead | change | rights&unix.LANDLOCK_ACCESS_FS_IOCTL_DEV, folder: true})
			}
		}
	}
	return out, nil
}

func readRule(path string, folder bool) rule {
	if folder {
		return rule{path: path, access: landlockRead, folder: true}
	}
	return rule{path: path, access: unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_EXECUTE}
}

// place is where a folder really is: a file system and a path in it. Two paths
// that a bind mount leads to the same folder have the same place.
type place struct{ device, path string }

type mount struct {
	place
	point string
}

type mountTable []mount

func readMounts() (mountTable, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, fmt.Errorf("read mount namespace: %w", err)
	}
	return parseMounts(string(data)), nil
}

func parseMounts(data string) mountTable {
	var out mountTable
	for line := range strings.SplitSeq(data, "\n") {
		if fields := strings.Fields(line); len(fields) >= 6 {
			out = append(out, mount{place{fields[2], unescapeMountPath(fields[3])}, unescapeMountPath(fields[4])})
		}
	}
	return out
}

// at finds the place of one path. Of several mounts on one point the last is seen.
func (t mountTable) at(path string) place {
	best := mount{point: ""}
	for _, m := range t {
		if within(m.point, path) && len(m.point) >= len(best.point) {
			best = m
		}
	}
	relative, _ := filepath.Rel(best.point, path)
	return place{best.device, filepath.Join(best.path, relative)}
}

// places lists the place of a folder and those of everything mounted in it.
func (t mountTable) places(path string) []place {
	path = filepath.Clean(path)
	out := []place{t.at(path)}
	for _, m := range t {
		if m.point != path && within(path, m.point) {
			out = append(out, m.place)
		}
	}
	return out
}

func (t mountTable) placesOf(paths []string) []place {
	var out []place
	for _, path := range paths {
		// The folder may be reached through a link, such as /var/run.
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		out = append(out, t.places(path)...)
	}
	return out
}

func within(folder, path string) bool {
	relative, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(relative)
}

// covers reports whether one of the folders holds one of the others.
func covers(folders, others []place) bool {
	for _, folder := range folders {
		for _, other := range others {
			if folder.device == other.device && within(folder.path, other.path) {
				return true
			}
		}
	}
	return false
}

func overlap(a, b []place) bool { return covers(a, b) || covers(b, a) }

// around opens a folder for reading but leaves out the closed places in it. A
// rule always includes everything below it, so the parents of a closed place are
// opened entry by entry and cannot themselves be listed.
func (t mountTable) around(path string, closed []place) []rule {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		return nil // A link is followed by the kernel, which then asks for its target.
	}
	places := t.places(path)
	if !overlap(places, closed) {
		open := readRule(path, info.IsDir())
		open.found = true
		return []rule{open}
	}
	if !info.IsDir() || covers(closed, places[:1]) {
		return nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil
	}
	var out []rule
	for _, entry := range entries {
		out = append(out, t.around(filepath.Join(path, entry.Name()), closed)...)
	}
	return out
}
