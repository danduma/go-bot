//go:build linux

package executor

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// keptCapabilities is all that the owner's programs keep of root's rights: writing
// in folders that belong to somebody else, such as a channel's or one that the
// computer shares with the container. Landlock still decides which. Programs for
// other people keep nothing.
const keptCapabilities = uint64(1) << unix.CAP_DAC_OVERRIDE

// dropPrivileges gives up for good what Landlock does not cover. It needs
// no_new_privs, which also keeps a later program from getting any of it back.
//
// A program for other people changes to SharedUser. Files and processes of the Host
// belong to root, so the kernel's ordinary rules then refuse to change a file's
// mode, owner, dates or attributes, and to signal a process, on every version.
//
// The owner's programs stay root, like the files in the lasting home. They cannot
// change owners or attributes, but these gaps remain:
//   - They can change the mode and dates of root's files, also of hidden ones whose
//     path they know. Landlock has no rule for that, and the calls are too common to
//     refuse. What is in the files stays out of reach.
//   - Before ABI 6 they can signal other processes of root by number. filterCalls
//     refuses the Host's own, but not its threads, which have numbers too.
func dropPrivileges(access Access) error {
	// Like all that happens here, this concerns only the thread that becomes the
	// program. The usual functions would change every thread.
	if !access.Owner || len(access.Groups) > 0 {
		groups := make([]uint32, len(access.Groups))
		for index, group := range access.Groups {
			groups[index] = uint32(group)
		}
		if _, _, errno := unix.Syscall(unix.SYS_SETGROUPS, uintptr(len(groups)), uintptr(unsafe.Pointer(unsafe.SliceData(groups))), 0); errno != 0 {
			return fmt.Errorf("set groups: %w", errno)
		}
	}
	kept := keptCapabilities
	if access.Owner && access.Trial != nil {
		// Its files then have a group that no other file has; see CleanSharedMemory.
		group := uintptr(access.Groups[0])
		if _, _, errno := unix.Syscall(unix.SYS_SETRESGID, group, group, group); errno != 0 {
			return fmt.Errorf("change the group: %w", errno)
		}
	}
	if !access.Owner {
		kept = 0
		// Without rights nobody can raise a limit again. The kernel counts by user, but
		// does not count root, so the owner's programs have no such limit.
		var limit unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_NPROC, &limit); err != nil {
			return fmt.Errorf("read the limit on processes: %w", err)
		}
		most := uint64(SharedProcesses)
		if access.Trial != nil {
			// Room that no other program can take, because all of them stop before it.
			most += uint64(access.Trial.Processes)
		}
		limit.Max = min(limit.Max, most)
		limit.Cur = limit.Max
		if err := unix.Setrlimit(unix.RLIMIT_NPROC, &limit); err != nil {
			return fmt.Errorf("limit processes: %w", err)
		}
		for _, number := range []uintptr{unix.SYS_SETRESGID, unix.SYS_SETRESUID} {
			if _, _, errno := unix.Syscall(number, SharedUser, SharedUser, SharedUser); errno != 0 {
				return fmt.Errorf("change the user: %w", errno)
			}
		}
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&header, &data[0]); err != nil {
		return fmt.Errorf("read capabilities: %w", err)
	}
	for index := range data {
		kept := uint32(kept >> (32 * index))
		data[index].Effective &= kept
		data[index].Permitted &= kept
		data[index].Inheritable = 0
	}
	if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return fmt.Errorf("clear ambient capabilities: %w", err)
	}
	if err := unix.Capset(&header, &data[0]); err != nil {
		return fmt.Errorf("drop capabilities: %w", err)
	}
	return filterCalls(access, os.Getppid())
}

// endFirst makes the kernel end this program, and whatever it starts, before the Host
// when memory runs out. 1000 counts as all the memory there is, so size does not
// matter. The program cannot take it back, because it cannot write in /proc.
func endFirst() error {
	if err := os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0); err != nil {
		return fmt.Errorf("give up memory first: %w", err)
	}
	return nil
}

// Channels work with what the Host and the owner leave over. The owner's own programs
// give way to the Host a little, which is enough for it: a busy program at 5 gets a
// third of the time of one at 0. None of them can go back, as that takes a capability.
const (
	ownerNice  = 5
	sharedNice = 19
)

func giveWay(owner bool) error {
	nice := sharedNice
	if owner {
		nice = ownerNice
	}
	// 0 is this thread, which becomes the program.
	if err := unix.Setpriority(unix.PRIO_PROCESS, 0, nice); err != nil {
		return fmt.Errorf("give way to the Host: %w", err)
	}
	return nil
}

// call says what becomes of a system call: always, or if one argument has one of
// the values, or none of them.
type call struct {
	number   uint32
	argument uint32
	values   []uint32
	except   bool
	result   unix.Errno // 0 is success, although nothing was done
}

const fiosetown = 0x8901 // FIOSETOWN, which the unix package lacks

// limitedCalls lists what Landlock does not cover.
func limitedCalls(access Access, host int) []call {
	const everybody, first = ^uint32(0), 1
	processes := []uint32{first, uint32(host)}
	calls := []call{
		// Signals to everybody, to the first process and to the Host, which starts
		// this program, with the calls that lead to the same.
		{number: unix.SYS_KILL, values: append([]uint32{everybody, uint32(-host)}, processes...), result: unix.EPERM},
		{number: unix.SYS_TKILL, values: processes, result: unix.EPERM},
		{number: unix.SYS_TGKILL, values: processes, result: unix.EPERM},
		{number: unix.SYS_RT_SIGQUEUEINFO, values: processes, result: unix.EPERM},
		{number: unix.SYS_RT_TGSIGQUEUEINFO, values: processes, result: unix.EPERM},
		{number: unix.SYS_PIDFD_OPEN, values: processes, result: unix.EPERM},
		{number: unix.SYS_FCNTL, argument: 1, values: []uint32{unix.F_SETOWN, unix.F_SETOWN_EX}, result: unix.EPERM},
		{number: unix.SYS_IOCTL, argument: 1, values: []uint32{fiosetown, unix.SIOCSPGRP}, result: unix.EPERM},
		// A limit on its processor time ends another process. 0 is the caller.
		{number: unix.SYS_PRLIMIT64, values: []uint32{0}, except: true, result: unix.EPERM},
		// Its work is not seen by this filter. Programs do without it.
		{number: unix.SYS_IO_URING_SETUP, result: unix.ENOSYS},
	}
	if access.Offline {
		// Landlock knows only TCP, and allows ports and not addresses.
		calls = append(calls, call{number: unix.SYS_SOCKET, values: []uint32{unix.AF_UNIX}, except: true, result: unix.EPERM})
	}
	if !access.Owner {
		// Landlock does not limit watching a folder, which tells the names of other
		// sessions' files. Creating a watcher stays allowed: OpenCode's library waits
		// for ever when that fails, but copes when a folder cannot be added to one.
		return append(calls,
			call{number: unix.SYS_INOTIFY_ADD_WATCH, result: unix.EPERM},
			call{number: unix.SYS_FANOTIFY_INIT, result: unix.EPERM})
	}
	// Changing an owner reports success and does nothing. tar, run by root, wants to
	// restore the owners in an archive and fails if it cannot.
	for _, number := range ownerCalls {
		calls = append(calls, call{number: number})
	}
	// A filter cannot see an attribute's name, so all of them are refused, the way a
	// file system without attributes does it. The kernel itself refuses security.*
	// and trusted.* to a program without the capabilities.
	for _, number := range []uint32{unix.SYS_SETXATTR, unix.SYS_LSETXATTR, unix.SYS_FSETXATTR, unix.SYS_SETXATTRAT,
		unix.SYS_REMOVEXATTR, unix.SYS_LREMOVEXATTR, unix.SYS_FREMOVEXATTR, unix.SYS_REMOVEXATTRAT, unix.SYS_FILE_SETATTR} {
		calls = append(calls, call{number: number, result: unix.EOPNOTSUPP})
	}
	return calls
}

// filterCalls also refuses to list the sockets of the computer. Without that, and
// without /proc/net, the random names of other sessions' sockets stay unknown, which
// matters because Landlock limits connecting to them only from ABI 9.
func filterCalls(access Access, host int) error {
	architecture := uint32(unix.AUDIT_ARCH_AARCH64)
	if runtime.GOARCH == "amd64" {
		architecture = unix.AUDIT_ARCH_X86_64
	}
	const x32 = 0x40000000 // the same calls under other numbers
	answer := func(result unix.Errno) bpf.Instruction {
		return bpf.RetConstant{Val: unix.SECCOMP_RET_ERRNO | uint32(result)}
	}
	refuse := answer(unix.EPERM)
	allow := bpf.RetConstant{Val: unix.SECCOMP_RET_ALLOW}
	// struct seccomp_data: number, architecture, instruction pointer, arguments.
	argument := func(index uint32) bpf.Instruction { return bpf.LoadAbsolute{Off: 16 + 8*index, Size: 4} }
	filterProgram := []bpf.Instruction{
		bpf.LoadAbsolute{Off: 4, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: architecture, SkipTrue: 1},
		refuse,
		bpf.LoadAbsolute{Off: 0, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpLessThan, Val: x32, SkipTrue: 1},
		refuse,
	}
	for _, limited := range limitedCalls(access, host) {
		block := []bpf.Instruction{answer(limited.result)}
		if len(limited.values) > 0 {
			listed, others := answer(limited.result), bpf.Instruction(allow)
			if limited.except {
				listed, others = others, listed
			}
			block = []bpf.Instruction{argument(limited.argument)}
			for _, value := range limited.values {
				block = append(block, bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: value, SkipTrue: 1}, listed)
			}
			block = append(block, others)
		}
		filterProgram = append(filterProgram, bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: limited.number, SkipTrue: uint8(len(block))})
		filterProgram = append(filterProgram, block...)
	}
	filterProgram = append(filterProgram,
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: unix.SYS_SOCKET, SkipTrue: 1},
		allow,
		argument(0),
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: unix.AF_NETLINK, SkipTrue: 1},
		allow,
		argument(2),
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: unix.NETLINK_SOCK_DIAG, SkipFalse: 1},
		refuse,
		allow,
	)
	program, err := bpf.Assemble(filterProgram)
	if err != nil {
		return err
	}
	filter := make([]unix.SockFilter, len(program))
	for index, instruction := range program {
		filter[index] = unix.SockFilter{Code: instruction.Op, Jt: instruction.Jt, Jf: instruction.Jf, K: instruction.K}
	}
	attached := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&attached)), 0, 0); err != nil {
		return fmt.Errorf("limit system calls: %w", err)
	}
	return nil
}

// trustFolders makes Git work in the folders that a program for other people was
// given. Git refuses a repository of another user, and one that may only be looked
// at still belongs to the Host. The owner's programs keep Git's refusal: a channel's
// repository can name programs for Git to run.
func trustFolders(environment []string) []string {
	const counter = "GIT_CONFIG_COUNT"
	count := 0
	var out []string
	for _, entry := range environment {
		if value, found := strings.CutPrefix(entry, counter+"="); found {
			count, _ = strconv.Atoi(value)
			continue
		}
		out = append(out, entry)
	}
	number := strconv.Itoa(count)
	return append(out, "GIT_CONFIG_KEY_"+number+"=safe.directory", "GIT_CONFIG_VALUE_"+number+"=*", counter+"="+strconv.Itoa(count+1))
}
