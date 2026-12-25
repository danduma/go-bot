//go:build linux

package executor

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// The kernel does not limit how many processes root has, and it counts SharedUser's
// together with all channels. So a program on trial has to ask the Host for every new
// process and thread, by a filter that hands the call over. Memory and disk are looked
// at every now and then, because they do not run out as fast.

const (
	creationsFile = sandboxReport + 1 // a socket on which the program's process hands over the filter
	lookInterval  = 100 * time.Millisecond
	// settled is how long the kernel needs to make a process that was allowed.
	settled = 50 * time.Millisecond
)

type supervisor struct {
	groups       []int
	limits       Trial
	folder       string
	ours, theirs *os.File
	reason       atomic.Pointer[string]
}

func newSupervisor(access Access) (*supervisor, error) {
	if len(access.Groups) == 0 || len(access.Own) == 0 {
		return nil, errors.New("a program on trial needs groups and a folder of its own")
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return &supervisor{groups: access.Groups, limits: *access.Trial, folder: access.Own[0],
		ours: os.NewFile(uintptr(pair[0]), "creations"), theirs: os.NewFile(uintptr(pair[1]), "creations")}, nil
}

func (s *supervisor) discard() {
	if s != nil {
		_ = s.ours.Close()
		_ = s.theirs.Close()
	}
}

func (s *supervisor) exceeded() string {
	if reason := s.reason.Load(); reason != nil {
		return *reason
	}
	return ""
}

// watch begins when the program has started, so what it handed over has arrived. It
// ends by itself after the last process of the program.
func (s *supervisor) watch() error {
	if s == nil {
		return nil
	}
	buffer, control := make([]byte, 1), make([]byte, unix.CmsgSpace(4))
	_, size, _, _, err := unix.Recvmsg(int(s.ours.Fd()), buffer, control, unix.MSG_DONTWAIT|unix.MSG_CMSG_CLOEXEC)
	if err != nil {
		return fmt.Errorf("limit the processes of a program on trial: %w", err)
	}
	if messages, err := unix.ParseSocketControlMessage(control[:size]); err == nil && len(messages) == 1 {
		if handed, err := unix.ParseUnixRights(&messages[0]); err == nil && len(handed) == 1 {
			go s.answer(handed[0])
		}
	}
	go s.look()
	return nil
}

// look also counts the processes, for a kernel that would not hand over the calls.
func (s *supervisor) look() {
	for {
		usage := usageOf(s.groups)
		var disk unix.Statfs_t
		switch {
		case !usage.alive:
			return
		case usage.processes > s.limits.Processes:
			s.end(fmt.Sprintf("it had more than %d processes and threads", s.limits.Processes))
		case usage.memory > s.limits.Memory:
			s.end(fmt.Sprintf("it used more than %d MB of memory", s.limits.Memory>>20))
		case unix.Statfs(s.folder, &disk) == nil && disk.Bavail*uint64(disk.Bsize) < s.limits.Room:
			s.end(fmt.Sprintf("it left less than %d MB on the disk", s.limits.Room>>20))
		}
		time.Sleep(lookInterval)
	}
}

// end kills everything that belongs to the program.
func (s *supervisor) end(reason string) {
	s.reason.CompareAndSwap(nil, &reason)
	for range 50 {
		if !eachOf(s.groups, func(process *os.Process, _ []byte) { _ = process.Kill() }) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The kernel's structures, see seccomp_unotify(2).
type creation struct {
	id         uint64
	pid, flags uint32
	call       [8]uint64
}
type decision struct {
	id    uint64
	value int64
	error int32
	flags uint32
}

// answer decides about every new process. To count them all each time would be slow,
// so it counts again only when there could be too many.
func (s *supervisor) answer(listener int) {
	defer unix.Close(listener)
	could := 1
	for {
		ready := []unix.PollFd{{Fd: int32(listener), Events: unix.POLLIN}}
		if _, err := unix.Poll(ready, -1); err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return
		}
		if ready[0].Revents&unix.POLLIN == 0 {
			return // nobody is left who could ask
		}
		var asked creation
		if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(listener), unix.SECCOMP_IOCTL_NOTIF_RECV, uintptr(unsafe.Pointer(&asked))); errno != 0 {
			continue // It was killed meanwhile.
		}
		if could >= s.limits.Processes && s.exceeded() == "" {
			time.Sleep(settled)
			could = usageOf(s.groups).processes
		}
		answer := decision{id: asked.id, flags: unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE}
		tooMany := could >= s.limits.Processes
		if tooMany || s.exceeded() != "" {
			answer = decision{id: asked.id, error: -int32(unix.EAGAIN)}
		}
		could++
		_, _, _ = unix.Syscall(unix.SYS_IOCTL, uintptr(listener), unix.SECCOMP_IOCTL_NOTIF_SEND, uintptr(unsafe.Pointer(&answer)))
		if tooMany && s.exceeded() == "" {
			reason := fmt.Sprintf("it had more than %d processes and threads", s.limits.Processes)
			s.reason.CompareAndSwap(nil, &reason)
			go s.end(reason) // The others go on asking until they are gone.
		}
	}
}

type usage struct {
	processes int // and threads
	memory    int64
	alive     bool
}

func usageOf(groups []int) usage {
	var total usage
	eachOf(groups, func(_ *os.Process, status []byte) {
		threads := field(status, "Threads")
		total.processes += int(max(threads, 1))
		total.memory += (field(status, "RssAnon") + field(status, "RssShmem")) << 10
		// One that has ended still has a number until its parent has asked for it.
		total.alive = total.alive || threads > 1 || !bytes.Contains(status, []byte("\nState:\tZ"))
	})
	return total
}

func field(status []byte, name string) int64 {
	_, rest, _ := bytes.Cut(status, []byte("\n"+name+":"))
	line, _, _ := bytes.Cut(rest, []byte("\n"))
	value, _, _ := strings.Cut(strings.TrimSpace(string(line)), " ")
	number, _ := strconv.ParseInt(value, 10, 64)
	return number
}

// eachOf calls do for every process that is in all of the groups, and reports whether
// one of them has not ended. It holds on to the process before it looks, so that the
// number cannot mean another one by then.
func eachOf(groups []int, do func(process *os.Process, status []byte)) (alive bool) {
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		process, err := os.FindProcess(pid)
		if err != nil {
			continue
		}
		if status, err := os.ReadFile("/proc/" + entry.Name() + "/status"); err == nil && inAll(status, groups) {
			alive = alive || !bytes.Contains(status, []byte("\nState:\tZ"))
			do(process, status)
		}
		_ = process.Release()
	}
	return alive
}

func inAll(status []byte, groups []int) bool {
	_, rest, _ := bytes.Cut(status, []byte("\nGroups:"))
	line, _, _ := bytes.Cut(rest, []byte("\n"))
	held := " " + string(bytes.TrimSpace(line)) + " "
	for _, group := range groups {
		if !strings.Contains(held, " "+strconv.Itoa(group)+" ") {
			return false
		}
	}
	return len(groups) > 0
}

// handOverCreations runs in the program's own process, right before it becomes the
// program: from then on the Host decides about new processes.
func handOverCreations() error {
	architecture := uint32(unix.AUDIT_ARCH_AARCH64)
	if runtime.GOARCH == "amd64" {
		architecture = unix.AUDIT_ARCH_X86_64
	}
	filterProgram := []bpf.Instruction{
		bpf.LoadAbsolute{Off: 4, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: architecture, SkipTrue: 1},
		bpf.RetConstant{Val: unix.SECCOMP_RET_ALLOW}, // filterCalls refuses these
		bpf.LoadAbsolute{Off: 0, Size: 4},
	}
	for _, number := range creationCalls {
		filterProgram = append(filterProgram, bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: number, SkipTrue: 1}, bpf.RetConstant{Val: unix.SECCOMP_RET_USER_NOTIF})
	}
	program, err := bpf.Assemble(append(filterProgram, bpf.RetConstant{Val: unix.SECCOMP_RET_ALLOW}))
	if err != nil {
		return err
	}
	attached := unix.SockFprog{Len: uint16(len(program)), Filter: (*unix.SockFilter)(unsafe.Pointer(&program[0]))}
	var rights []byte
	listener, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER,
		unix.SECCOMP_FILTER_FLAG_NEW_LISTENER|unix.SECCOMP_FILTER_FLAG_WAIT_KILLABLE_RECV, uintptr(unsafe.Pointer(&attached)))
	switch errno {
	case 0:
		rights = unix.UnixRights(int(listener))
	case unix.EBUSY:
		// The container's own runtime listens already, and only one can. The Host then
		// counts the processes every now and then.
	default:
		return fmt.Errorf("limit new processes: %w", errno)
	}
	return unix.Sendmsg(creationsFile, []byte{0}, rights, nil, 0)
}

// CleanSharedMemory removes what a program on trial left in /dev/shm, where only the
// owner's programs can write. It is known by its group.
func (a Access) CleanSharedMemory() error {
	const folder = "/dev/shm"
	if a.Trial == nil || len(a.Groups) == 0 {
		return errors.New("only a program on trial can be told from others")
	}
	entries, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, entry := range entries {
		var stat unix.Stat_t
		path := filepath.Join(folder, entry.Name())
		if unix.Lstat(path, &stat) == nil && int(stat.Gid) == a.Groups[0] {
			err = errors.Join(err, os.RemoveAll(path))
		}
	}
	return err
}
