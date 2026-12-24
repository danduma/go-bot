//go:build linux

package executor

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// keptCapabilities let a program running as root treat files the way root does,
// which tar, npm and pip rely on. Landlock still decides which files. All others
// go; with CAP_NET_RAW a program could read the Host's token off the network.
const keptCapabilities = uint64(1)<<unix.CAP_CHOWN | 1<<unix.CAP_DAC_OVERRIDE | 1<<unix.CAP_FOWNER | 1<<unix.CAP_FSETID |
	1<<unix.CAP_KILL | 1<<unix.CAP_SETGID | 1<<unix.CAP_SETUID | 1<<unix.CAP_SETFCAP | 1<<unix.CAP_NET_BIND_SERVICE

// dropPrivileges gives up for good what Landlock does not cover. It needs
// no_new_privs, which also keeps a later program from getting any of it back.
func dropPrivileges(owner bool) error {
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&header, &data[0]); err != nil {
		return fmt.Errorf("read capabilities: %w", err)
	}
	for index := range data {
		kept := uint32(keptCapabilities >> (32 * index))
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
	return filterCalls(owner)
}

// filterCalls refuses the system calls that tell the names of other sessions'
// files. Listing the sockets of the computer is one of them. Without it, and
// without /proc/net, their random names stay unknown, which matters because
// Landlock limits connecting to them only from ABI 9. Watching a folder is another,
// which Landlock does not limit at all; a program that works for other people
// cannot do that anywhere.
func filterCalls(owner bool) error {
	architecture := uint32(unix.AUDIT_ARCH_AARCH64)
	// Creating a watcher stays allowed: OpenCode's library waits for ever when that
	// fails, but copes when a folder cannot be added to one.
	refused := []uint32{unix.SYS_INOTIFY_ADD_WATCH, unix.SYS_FANOTIFY_INIT}
	if runtime.GOARCH == "amd64" {
		architecture = unix.AUDIT_ARCH_X86_64
	}
	if owner {
		refused = nil
	}
	const x32 = 0x40000000 // the same calls under other numbers
	refuse := bpf.RetConstant{Val: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)}
	allow := bpf.RetConstant{Val: unix.SECCOMP_RET_ALLOW}
	// struct seccomp_data: number, architecture, instruction pointer, arguments.
	filterProgram := []bpf.Instruction{
		bpf.LoadAbsolute{Off: 4, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: architecture, SkipTrue: 1},
		refuse,
		bpf.LoadAbsolute{Off: 0, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpLessThan, Val: x32, SkipTrue: 1},
		refuse,
	}
	for _, number := range refused {
		filterProgram = append(filterProgram, bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: number, SkipTrue: 1}, refuse)
	}
	filterProgram = append(filterProgram,
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: unix.SYS_SOCKET, SkipTrue: 1},
		allow,
		bpf.LoadAbsolute{Off: 16, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: unix.AF_NETLINK, SkipTrue: 1},
		allow,
		bpf.LoadAbsolute{Off: 32, Size: 4},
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
