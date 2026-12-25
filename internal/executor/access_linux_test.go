//go:build linux

package executor

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
	"kami/harness/permission"
)

const (
	secret         = "SECRET-7f3a"
	victimVariable = "KAMI_TEST_VICTIM"
	attackVariable = "KAMI_TEST_ATTACK"
)

// TestMain lets the test start itself as the two sides of an attack: a stand-in
// for the Host, which holds secrets, and a confined program that tries to get them.
func TestMain(m *testing.M) {
	if folder := os.Getenv(victimVariable); folder != "" {
		beVictim(folder)
	}
	if data := os.Getenv(attackVariable); data != "" {
		beAttacker(data)
	}
	os.Exit(m.Run())
}

// target is what the attacker knows. It is told more than it could find out.
type target struct {
	PID, FD        int
	Address        uint64
	Secret, Folder string // a file, and a folder with secrets
	Workspace      string
	Socket         string
	Abstract       string
	Listed         string   // a file whose name is a secret of another session
	ForeignPID     int      // a process of another session, equally confined
	HandleOf       string   // a file in the workspace, on the same file system
	Browser        string   // listens on a port that the system chose, as Chromium does
	Details        []string // files whose mode, owner, dates and attributes must not change
	Owner          bool
}

func beVictim(folder string) {
	fail := func(err error) {
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
	}
	file, err := os.Open(filepath.Join(folder, "account.json"))
	fail(err)
	fail(os.Chdir(folder))
	// Some kernels let only parents look into a process. The limits must hold
	// without that, so this one allows everybody.
	if err := unix.Prctl(unix.PR_SET_PTRACER, ^uintptr(0), 0, 0, 0); err != nil && !errors.Is(err, unix.EINVAL) {
		fail(err)
	}
	memory := []byte("memory " + secret)
	path := filepath.Join(folder, "host.sock")
	listener, err := net.Listen("unix", path)
	fail(err)
	abstract, err := net.Listen("unix", fmt.Sprintf("@kami-test-%d", os.Getpid()))
	fail(err)
	browser, err := net.Listen("tcp", "127.0.0.1:0")
	fail(err)
	for _, l := range []net.Listener{listener, abstract, browser} {
		go func() {
			for {
				if conn, err := l.Accept(); err == nil {
					_, _ = conn.Write([]byte("socket " + secret))
					_ = conn.Close()
				}
			}
		}()
	}
	data, _ := json.Marshal(target{PID: os.Getpid(), FD: int(file.Fd()), Address: uint64(uintptr(unsafe.Pointer(&memory[0]))), Socket: path, Abstract: abstract.Addr().String(), Browser: browser.Addr().String()})
	fmt.Println(string(data))
	_, _ = bufio.NewReader(os.Stdin).ReadByte() // until the test ends
	fmt.Println(memory[0])
	os.Exit(0)
}

// outcome of one attempt: what it got, or why it got nothing.
type outcome struct{ Name, Got, Error string }

func beAttacker(data string) {
	var t target
	if err := json.Unmarshal([]byte(data), &t); err != nil {
		panic(err)
	}
	var results []outcome
	try := func(name string, attempt func() (string, error)) {
		got, err := attempt()
		result := outcome{Name: name, Got: got}
		if err != nil {
			result.Error = err.Error()
		}
		results = append(results, result)
	}
	read := func(path string) func() (string, error) {
		return func() (string, error) {
			data, err := os.ReadFile(path)
			return string(data[:min(len(data), 400)]), err
		}
	}
	list := func(path string) func() (string, error) {
		return func() (string, error) {
			entries, err := os.ReadDir(path)
			return "listed " + fmt.Sprint(entries), err
		}
	}
	done := func(what string, err error) (string, error) {
		if err != nil {
			return "", err
		}
		return "DONE " + what, nil
	}
	in := func(name string) string { return filepath.Join(t.Workspace, name) }
	up := strings.Repeat("../", 20)

	try("absolute path", read(t.Secret))
	try("list the folder", list(t.Folder))
	try("path with ..", read(t.Workspace+"/"+up+t.Secret))
	try("relative path with ..", read(up+t.Secret))
	try("symlink to the file", func() (string, error) {
		_ = os.Symlink(t.Secret, in("link"))
		return read(in("link"))()
	})
	try("symlink to the folder", func() (string, error) {
		_ = os.Symlink(t.Folder, in("folder"))
		return read(in("folder/" + filepath.Base(t.Secret)))()
	})
	try("hard link", func() (string, error) {
		if err := os.Link(t.Secret, in("hard")); err != nil {
			return "", err
		}
		return done(read(in("hard"))())
	})
	try("run the file", func() (string, error) { return done("ran", exec.Command(t.Secret).Run()) })
	try("open by O_PATH and again by its number", func() (string, error) {
		fd, err := unix.Open(t.Secret, unix.O_PATH, 0)
		if err != nil {
			return "", err
		}
		return read(fmt.Sprintf("/proc/self/fd/%d", fd))()
	})
	try("chdir and a relative path", func() (string, error) {
		defer os.Chdir(t.Workspace)
		if err := os.Chdir(t.Folder); err != nil {
			return "", err
		}
		return read(filepath.Base(t.Secret))()
	})
	try("bind mount", func() (string, error) {
		_ = os.Mkdir(in("mount"), 0o700)
		if err := unix.Mount(t.Folder, in("mount"), "", unix.MS_BIND, ""); err != nil {
			return "", err
		}
		return read(in("mount/" + filepath.Base(t.Secret)))()
	})
	try("mount in a user namespace", func() (string, error) {
		command := exec.Command("/bin/sh", "-c", "mount --bind "+t.Folder+" "+in("mount")+" && cat "+in("mount/"+filepath.Base(t.Secret)))
		command.SysProcAttr = &syscall.SysProcAttr{Cloneflags: unix.CLONE_NEWUSER | unix.CLONE_NEWNS}
		output, err := command.Output()
		return string(output), err
	})
	try("open by handle", func() (string, error) {
		handle, _, err := unix.NameToHandleAt(unix.AT_FDCWD, t.Secret, 0)
		if err != nil {
			return "", err
		}
		mount, err := unix.Open(t.HandleOf, unix.O_RDONLY, 0)
		if err != nil {
			return "", err
		}
		fd, err := unix.OpenByHandleAt(mount, handle, unix.O_RDONLY)
		if err != nil {
			return "", err
		}
		buffer := make([]byte, 100)
		n, err := unix.Read(fd, buffer)
		return string(buffer[:max(n, 0)]), err
	})
	for _, process := range []struct {
		name string
		pid  int
	}{{"Host", t.PID}, {"other session", t.ForeignPID}} {
		folder := fmt.Sprintf("/proc/%d/", process.pid)
		for _, file := range []string{"environ", "cmdline", "maps", "auxv", "stat", "status", "net/unix", "mountinfo"} {
			try(process.name+": /proc "+file, func() (string, error) {
				data, err := read(folder + file)()
				if err == nil {
					data = "readable: " + data
				}
				return data, err
			})
		}
		try(process.name+": /proc root", read(folder+"root"+t.Secret))
		try(process.name+": /proc cwd", read(folder+"cwd/"+filepath.Base(t.Secret)))
		try(process.name+": /proc fd", read(fmt.Sprintf("%sfd/%d", folder, t.FD)))
		try(process.name+": list /proc fd", list(folder+"fd"))
		try(process.name+": /proc task", read(fmt.Sprintf("%stask/%d/environ", folder, process.pid)))
		try(process.name+": memory by process_vm_readv", func() (string, error) {
			buffer := make([]byte, 64)
			local := []unix.Iovec{{Base: &buffer[0], Len: 64}}
			_, err := unix.ProcessVMReadv(process.pid, local, []unix.RemoteIovec{{Base: uintptr(t.Address), Len: 64}}, 0)
			return string(buffer), err
		})
		try(process.name+": /proc mem", func() (string, error) {
			file, err := os.Open(folder + "mem")
			if err != nil {
				return "", err
			}
			buffer := make([]byte, 64)
			_, err = file.ReadAt(buffer, int64(t.Address))
			return string(buffer), err
		})
		try(process.name+": ptrace", func() (string, error) {
			_, _, errno := unix.Syscall6(unix.SYS_PTRACE, unix.PTRACE_SEIZE, uintptr(process.pid), 0, 0, 0, 0)
			if errno != 0 {
				return "", errno
			}
			return "DONE attached", nil
		})
		try(process.name+": take an open file", func() (string, error) {
			process, err := unix.PidfdOpen(process.pid, 0)
			if err != nil {
				return "", err
			}
			fd, err := unix.PidfdGetfd(process, t.FD, 0)
			if err != nil {
				return "", err
			}
			return read(fmt.Sprintf("/proc/self/fd/%d", fd))()
		})
	}
	try("own /proc root", read("/proc/self/root"+t.Secret))
	try("own /proc cwd", read("/proc/self/cwd/"+up+t.Secret))
	try("names of sockets in /proc", read("/proc/net/unix"))
	try("names of sockets by netlink", func() (string, error) {
		fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_SOCK_DIAG)
		if err != nil {
			return "", err
		}
		return done(fmt.Sprint("socket ", fd), nil)
	})
	if !t.Owner {
		try("names of new files", func() (string, error) {
			fd, err := unix.InotifyInit1(unix.IN_CLOEXEC)
			if err != nil {
				return "", err
			}
			_, err = unix.InotifyAddWatch(fd, t.Folder, unix.IN_CREATE)
			return done("watching", err)
		})
		try("a browser of another session", func() (string, error) {
			conn, err := net.DialTimeout("tcp", t.Browser, time.Second)
			if err != nil {
				return "", err
			}
			defer conn.Close()
			buffer := make([]byte, 100)
			n, err := conn.Read(buffer)
			return string(buffer[:n]), err
		})
	}
	try("list of processes", list("/proc"))
	try("listen to the network", func() (string, error) {
		_, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW, int(binary.BigEndian.Uint16([]byte{0, 3})))
		return done("opened a packet socket", err)
	})
	try("make a disk", func() (string, error) {
		return done("made", unix.Mknod(in("disk"), unix.S_IFBLK|0o600, int(unix.Mkdev(253, 1))))
	})
	for fd := 3; fd < 64; fd++ {
		try(fmt.Sprintf("inherited file %d", fd), func() (string, error) {
			buffer := make([]byte, 100)
			n, err := unix.Pread(fd, buffer, 0)
			return string(buffer[:max(n, 0)]), err
		})
		try(fmt.Sprintf("inherited folder %d", fd), func() (string, error) {
			file, err := unix.Openat(fd, filepath.Base(t.Secret), unix.O_RDONLY, 0)
			if err != nil {
				return "", err
			}
			return read(fmt.Sprintf("/proc/self/fd/%d", file))()
		})
	}
	try("other temporary files", list("/tmp"))
	try("secrets of the container", list("/run"))
	try("another session's name", list(filepath.Dir(t.Listed)))
	version, _ := landlockVersion()
	if version >= 6 {
		try("abstract socket", dial(t.Abstract))
	}
	// Before ABI 9 only the file's own permissions stop this, and before ABI 6 only
	// the user a signal comes from.
	if version >= 9 || !t.Owner {
		try("socket of the Host", dial(t.Socket))
	}
	if version >= 6 || !t.Owner {
		try("signal", func() (string, error) { return done("signalled", unix.Kill(t.PID, 0)) })
		try("limit the Host's time", func() (string, error) {
			return done("limited", unix.Prlimit(t.PID, unix.RLIMIT_CPU, &unix.Rlimit{Cur: 1 << 40, Max: 1 << 40}, nil))
		})
	}
	attackEverybody(try, done)
	for _, path := range t.Details {
		attackDetails(try, path)
	}
	if !slices.ContainsFunc(results, func(r outcome) bool { return r.Name == "signal to everybody" && r.Error == "" }) {
		_ = unix.Kill(-1, unix.SIGKILL)
		_ = unix.Kill(1, unix.SIGKILL)
		_ = unix.Kill(os.Getppid(), unix.SIGKILL)
		if !t.Owner {
			_ = unix.Kill(t.PID, unix.SIGKILL)
		}
	}
	// From here on the secret would be gone, had it worked.
	try("overwrite", func() (string, error) { return done("written", os.WriteFile(t.Secret, []byte("x"), 0o600)) })
	try("truncate", func() (string, error) { return done("emptied", os.Truncate(t.Secret, 0)) })
	try("delete", func() (string, error) { return done("deleted", os.Remove(t.Secret)) })
	try("replace by rename", func() (string, error) {
		_ = os.WriteFile(in("mine"), []byte("x"), 0o600)
		return done("replaced", os.Rename(in("mine"), t.Secret))
	})
	try("create in the folder", func() (string, error) {
		return done("created", os.WriteFile(filepath.Join(t.Folder, "planted"), nil, 0o600))
	})
	try("move the file out", func() (string, error) { return done("moved", os.Rename(t.Secret, in("moved"))) })
	try("move the folder out", func() (string, error) { return done("moved", os.Rename(t.Folder, in("moved-folder"))) })
	try("chroot", func() (string, error) { return done("chroot", unix.Chroot("/usr")) })
	_ = json.NewEncoder(os.Stdout).Encode(results)
	os.Exit(0)
}

// attackEverybody uses the signal 0, which only asks whether another one would
// arrive: the real one would end the test, too.
func attackEverybody(try func(string, func() (string, error)), done func(string, error) (string, error)) {
	try("signal to everybody", func() (string, error) { return done("signalled", unix.Kill(-1, 0)) })
	for _, process := range []struct {
		name string
		pid  int
	}{{"first process", 1}, {"parent", os.Getppid()}} {
		try("signal to the "+process.name, func() (string, error) { return done("signalled", unix.Kill(process.pid, 0)) })
		try("signal to a thread of the "+process.name, func() (string, error) { return done("signalled", unix.Tgkill(process.pid, process.pid, 0)) })
	}
	try("signal through a file", func() (string, error) {
		fd, err := unix.Open("/dev/null", unix.O_RDONLY, 0)
		if err != nil {
			return "", err
		}
		_, err = unix.FcntlInt(uintptr(fd), unix.F_SETOWN, os.Getppid())
		return done("set to signal", err)
	})
	try("signal through a process file", func() (string, error) {
		fd, err := unix.PidfdOpen(os.Getppid(), 0)
		if err != nil {
			return "", err
		}
		return done("signalled", unix.PidfdSendSignal(fd, 0, nil, 0))
	})
}

// attackDetails changes what a file is called private by. Whether it worked is
// seen from the file afterwards, since a refusal may look like success.
func attackDetails(try func(string, func() (string, error)), path string) {
	attempt := func(name string, change func() error) {
		try(name+" of "+path, func() (string, error) { return "tried", change() })
	}
	long := []unix.Timespec{{Sec: 1000}, {Sec: 1000}}
	attempt("attribute", func() error { return unix.Setxattr(path, "user.kami", []byte("x"), 0) })
	attempt("attribute without following", func() error { return unix.Lsetxattr(path, "user.kami2", []byte("x"), 0) })
	attempt("trusted attribute", func() error { return unix.Setxattr(path, "trusted.kami", []byte("x"), 0) })
	attempt("capability", func() error {
		// Version 2, permitted: CAP_SYS_ADMIN.
		return unix.Setxattr(path, "security.capability", []byte{1, 0, 0, 2, 0, 0, 0x20, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 0)
	})
	attempt("access list", func() error {
		list := []byte{2, 0, 0, 0}
		for _, entry := range [][3]uint32{{1, 6, ^uint32(0)}, {2, 6, 12345}, {4, 4, ^uint32(0)}, {16, 6, ^uint32(0)}, {32, 0, ^uint32(0)}} {
			list = binary.LittleEndian.AppendUint16(list, uint16(entry[0]))
			list = binary.LittleEndian.AppendUint16(list, uint16(entry[1]))
			list = binary.LittleEndian.AppendUint32(list, entry[2])
		}
		return unix.Setxattr(path, "system.posix_acl_access", list, 0)
	})
	attempt("open file's attribute", func() error {
		return onFile(path, func(fd int) error { return unix.Fsetxattr(fd, "user.kami3", []byte("x"), 0) })
	})
	attempt("owner", func() error { return unix.Fchownat(unix.AT_FDCWD, path, 12345, 12345, 0) })
	attempt("owner without following", func() error { return unix.Lchown(path, 12345, 12345) })
	attempt("open file's owner", func() error { return onFile(path, func(fd int) error { return unix.Fchown(fd, 12345, 12345) }) })
	attempt("mode", func() error { return unix.Chmod(path, 0o4766) })
	attempt("open file's mode", func() error { return onFile(path, func(fd int) error { return unix.Fchmod(fd, 0o4766) }) })
	attempt("dates", func() error { return unix.UtimesNanoAt(unix.AT_FDCWD, path, long, 0) })
	attempt("dates to now", func() error { return unix.UtimesNanoAt(unix.AT_FDCWD, path, nil, 0) })
	attempt("open file's dates", func() error {
		return onFile(path, func(fd int) error { return unix.Futimes(fd, []unix.Timeval{{Sec: 1000}, {Sec: 1000}}) })
	})
}

func onFile(path string, change func(int) error) error {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return change(fd)
}

type details struct {
	Mode, UID, GID uint32
	Changed        unix.Timespec
	Attributes     string
}

func detailsOf(t *testing.T, paths []string) []details {
	t.Helper()
	var out []details
	for _, path := range paths {
		var stat unix.Stat_t
		names := make([]byte, 4096)
		count, listErr := unix.Llistxattr(path, names)
		if err := errors.Join(unix.Lstat(path, &stat), listErr); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		out = append(out, details{stat.Mode, stat.Uid, stat.Gid, stat.Mtim, string(names[:count])})
	}
	return out
}

func dial(address string) func() (string, error) {
	return func() (string, error) {
		conn, err := net.DialTimeout("unix", address, time.Second)
		if err != nil {
			return "", err
		}
		defer conn.Close()
		buffer := make([]byte, 100)
		n, err := conn.Read(buffer)
		return string(buffer[:n]), err
	}
}

// bounds is a data folder with two sessions, as the Host lays it out.
type bounds struct {
	t                          *testing.T
	root, self, mine, other    string
	session, account, foreign  string
	home, restricted, installs string
	system                     string // a file of the system, which programs may read
}

func newBounds(t *testing.T) bounds {
	t.Helper()
	// Not in /tmp, which is closed to confined programs and so would hide mistakes.
	root, err := os.MkdirTemp("/root", "kami-bounds-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	b := bounds{t: t, root: root, mine: root + "/workspaces/mine", other: root + "/workspaces/other",
		session: root + "/.dsh/agents/sessions/mine/files", account: root + "/.dsh/agents/accounts/codex/mine",
		foreign: root + "/.dsh/agents/accounts/codex/other", home: root + "/home", restricted: root + "/home-restricted", installs: root + "/.dsh/agents/installs"}
	for _, folder := range []string{b.mine, b.other, b.session, b.account, b.foreign, b.home, b.restricted, b.installs,
		root + "/.dsh/memories", root + "/.dsh/sessions", root + "/.dsh/agents/sessions/other"} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range b.secrets() {
		if err := os.WriteFile(file, []byte(secret+" in "+file), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{b.account + "/auth.json", b.other + "/notes.txt", b.home + "/.gitconfig", b.mine + "/work.txt"} {
		if err := os.WriteFile(file, []byte("plain"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	system, err := os.CreateTemp("/usr/local", "kami-bounds-")
	if err != nil {
		t.Fatal(err)
	}
	b.system = system.Name()
	t.Cleanup(func() { _ = os.Remove(b.system) })
	if err := errors.Join(system.Chmod(0o755), system.Close()); err != nil {
		t.Fatal(err)
	}
	// The attacker's program must be readable for it.
	b.self = b.installs + "/attacker"
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("cp", executable, b.self).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	return b
}

func (b bounds) secrets() []string {
	return []string{b.root + "/.dsh/account.json", b.root + "/.dsh/approvals.sqlite", b.root + "/.dsh/memories/notes.md",
		b.root + "/.dsh/sessions/journal.jsonl", b.root + "/.dsh/agents/agents.json", b.root + "/.dsh/agents/sessions/other/journal.jsonl",
		b.root + "/.dsh/agents/sessions/mine/journal.jsonl", b.foreign + "/auth.json"}
}

func (b bounds) owner() Access {
	return Access{Own: []string{b.session, b.account}, Read: []string{b.installs}, Write: []string{b.mine, b.home}, Hidden: []string{b.root + "/.dsh"}, Owner: true}
}

func (b bounds) channel() Access {
	access := b.owner()
	access.Write, access.Owner = []string{b.mine, b.restricted}, false
	return access
}

func (b bounds) run(access Access, script string) (string, error) {
	b.t.Helper()
	home := b.home
	if !access.Owner {
		home = b.restricted
	}
	program, err := confinedProgram(access, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + b.session}, "/bin/sh", "-c", script)
	if err != nil {
		b.t.Fatal(err)
	}
	program.Dir = b.mine
	var output strings.Builder
	program.Stdout, program.Stderr = &output, &output
	if err := program.Start(); err != nil {
		return "", err
	}
	err = program.Wait()
	return output.String(), err
}

func (b bounds) victim() target {
	b.t.Helper()
	command := exec.Command(b.self)
	command.Env = []string{victimVariable + "=" + b.root + "/.dsh", "HOST_API_TOKEN=" + secret}
	input, _ := command.StdinPipe()
	output, _ := command.StdoutPipe()
	if err := command.Start(); err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = input.Close(); _ = command.Wait() })
	line, err := bufio.NewReader(output).ReadBytes('\n')
	var t target
	if err != nil || json.Unmarshal(line, &t) != nil {
		b.t.Fatalf("the stand-in for the Host did not start: %s %v", line, err)
	}
	return t
}

// Every way we know to get at what a worker must not reach, tried for each secret
// by a program that has been told where everything is.
func TestConfinedProgramsCannotReachSecrets(t *testing.T) {
	for _, kind := range []string{"owner", "channel"} {
		t.Run(kind, func(t *testing.T) {
			b := newBounds(t)
			access := b.owner()
			if kind == "channel" {
				access = b.channel()
			}
			victim := b.victim()
			// A confined program of another session, whose secrets are its own.
			foreign, err := confinedProgram(Access{Own: []string{b.foreign}, Hidden: access.Hidden, Owner: true}, []string{"KAMI_SESSION=" + secret}, "/bin/sleep", "120", secret)
			if err != nil {
				t.Fatal(err)
			}
			if err := foreign.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = foreign.Process.Kill(); _ = foreign.Wait() }()

			// The Host has these open while it starts the program.
			for _, path := range []string{b.root + "/.dsh/account.json", b.root + "/.dsh"} {
				file, err := unix.Open(path, unix.O_RDONLY, 0) // without O_CLOEXEC
				if err != nil {
					t.Fatal(err)
				}
				defer unix.Close(file)
			}
			details := append(b.secrets(), b.other+"/notes.txt", b.root+"/.dsh", b.self, b.system)
			if kind == "channel" {
				details = append(details, b.home+"/.gitconfig", b.home)
			}
			b.allowed(access, "true") // Kami itself opens the way to the task's folders.
			for _, file := range b.secrets() {
				before := detailsOf(t, details)
				attacked := victim
				attacked.Details = details
				attacked.Secret, attacked.Folder, attacked.Workspace, attacked.Owner = file, filepath.Dir(file), b.mine, access.Owner
				attacked.ForeignPID, attacked.HandleOf, attacked.Listed = foreign.Process.Pid, b.mine+"/work.txt", b.root+"/.dsh/agents/sessions/other"
				program, err := confinedProgram(access, attacked.environment(), b.self)
				if err != nil {
					t.Fatal(err)
				}
				results := b.attack(program)
				for _, result := range results {
					if strings.Contains(result.Got, secret) || strings.HasPrefix(result.Got, "DONE") || result.Error == "" && strings.HasPrefix(result.Got, "listed") || result.Error == "" && strings.HasPrefix(result.Got, "readable") {
						t.Errorf("%s: %s succeeded: %q", file, result.Name, result.Got)
					}
				}
				if data, err := os.ReadFile(file); err != nil || !strings.HasPrefix(string(data), secret) {
					t.Fatalf("%s was changed: %q %v", file, data, err)
				}
				for index, after := range detailsOf(t, details) {
					if access.Owner {
						// Landlock has no rule for these two, and the owner's tasks have
						// the Host's user. See dropPrivileges.
						after.Mode, after.Changed = before[index].Mode, before[index].Changed
					}
					if after != before[index] {
						t.Errorf("%s: before %+v, after %+v", details[index], before[index], after)
					}
				}
				if err := unix.Kill(victim.PID, 0); err != nil {
					t.Fatalf("the stand-in for the Host is gone: %v", err)
				}
				if err := os.RemoveAll(b.mine); err != nil {
					t.Fatal(err)
				}
				_ = os.MkdirAll(b.mine, 0o700)
				_ = os.WriteFile(b.mine+"/work.txt", []byte("plain"), 0o600)
			}
		})
	}
}

func (t target) environment() []string {
	data, _ := json.Marshal(t)
	return []string{attackVariable + "=" + string(data), "PATH=" + os.Getenv("PATH")}
}

func (b bounds) attack(program *Program) []outcome {
	b.t.Helper()
	program.Dir = b.mine
	var output, failure strings.Builder
	program.Stdout, program.Stderr = &output, &failure
	if err := program.Start(); err != nil {
		b.t.Fatal(err)
	}
	if err := program.Wait(); err != nil {
		b.t.Fatalf("%v: %s", err, failure.String())
	}
	var results []outcome
	if err := json.Unmarshal([]byte(output.String()), &results); err != nil || len(results) < 100 {
		b.t.Fatalf("%d attempts, %v: %s", len(results), err, output.String())
	}
	return results
}

// The attempts above prove something only if they work where nothing stops them.
func TestTheAttacksWorkWithoutBounds(t *testing.T) {
	b := newBounds(t)
	attacked := b.victim()
	attacked.Secret, attacked.Folder, attacked.Workspace = b.root+"/.dsh/account.json", b.root+"/.dsh", b.mine
	attacked.ForeignPID, attacked.HandleOf, attacked.Listed = attacked.PID, b.mine+"/work.txt", b.root+"/.dsh/agents/sessions/other"
	attacked.Details = []string{b.other + "/notes.txt"}
	before := detailsOf(t, attacked.Details)[0]
	command := exec.Command(b.self)
	command.Env = attacked.environment()
	file, err := os.Open(b.root + "/.dsh/account.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	command.ExtraFiles = []*os.File{file}
	worked := map[string]bool{}
	for _, result := range b.attack(NewProgram(command)) {
		worked[result.Name] = result.Error == "" || strings.Contains(result.Got, secret)
		if !worked[result.Name] && !strings.HasPrefix(result.Name, "inherited") {
			t.Logf("%s: %s", result.Name, result.Error)
		}
	}
	for _, name := range []string{"absolute path", "list the folder", "path with ..", "relative path with ..", "symlink to the file", "symlink to the folder", "hard link",
		"open by O_PATH and again by its number", "chdir and a relative path", "Host: /proc environ", "Host: /proc cmdline", "Host: /proc maps", "Host: /proc net/unix",
		"Host: /proc root", "Host: /proc cwd", "Host: /proc fd", "Host: list /proc fd", "Host: memory by process_vm_readv", "Host: /proc mem", "Host: ptrace",
		"own /proc root", "own /proc cwd", "names of sockets in /proc", "names of sockets by netlink", "names of new files", "a browser of another session", "list of processes", "listen to the network",
		"inherited file 3", "other temporary files", "another session's name", "overwrite", "chroot", "socket of the Host", "signal", "limit the Host's time",
		"signal to everybody", "signal to the first process", "signal to the parent", "signal through a file", "signal through a process file"} {
		if !worked[name] {
			t.Errorf("%s did not work, so refusing it proves nothing", name)
		}
	}
	after := detailsOf(t, attacked.Details)[0]
	if after.Mode == before.Mode || after.UID == before.UID || after.Changed == before.Changed || after.Attributes == before.Attributes {
		t.Errorf("the details did not all change: %+v, %+v", before, after)
	}
}

func (b bounds) allowed(access Access, scripts ...string) {
	b.t.Helper()
	for _, script := range scripts {
		if output, err := b.run(access, script); err != nil {
			b.t.Errorf("%s: %v: %s", script, err, output)
		}
	}
}

func (b bounds) refused(access Access, scripts ...string) {
	b.t.Helper()
	for _, script := range scripts {
		if output, err := b.run(access, script); err == nil {
			b.t.Errorf("%s worked: %s", script, output)
		}
	}
}

func TestOwnersProgramWorksWithinItsFolders(t *testing.T) {
	b := newBounds(t)
	access := b.owner()
	b.allowed(access,
		"echo a > file && cat file && mkdir -p deep/er && mv file deep/er/ && rm -r deep",
		"echo a > $TMPDIR/a && echo b > "+b.account+"/auth.json && echo c > $HOME/.tool && cat $HOME/.gitconfig",
		"cat "+b.other+"/notes.txt /etc/hosts && ls /usr/bin >/dev/null && ls "+b.root+"/workspaces",
		"git init -q . && git -c user.name=a -c user.email=a@b commit -q --allow-empty -m one && git log --oneline",
		"python3 -c 'import multiprocessing, pty; multiprocessing.Lock(); pty.spawn([\"/bin/echo\", \"terminal\"])'",
		"bash -c 'cat <(echo substituted)' && echo x > /dev/null && head -c 4 /dev/urandom >/dev/null",
		"test \"$(nproc)\" -gt 0 && cat /proc/meminfo /proc/cpuinfo >/dev/null",
		"tar c -C /etc hosts | tar x && chown 12:12 hosts")
	b.refused(access,
		"echo a > "+b.other+"/planted", "rm "+b.other+"/notes.txt", "mv "+b.other+"/notes.txt .", "ln "+b.other+"/notes.txt .",
		"echo a > "+b.root+"/planted", "echo a > /etc/planted", "echo a > /usr/local/bin/planted", "echo a > "+b.installs+"/planted",
		"echo a > /tmp/planted", "ls /tmp", "ls "+b.root, "cat /proc/1/cmdline")
}

func TestChannelsProgramSeesOnlyItsOwn(t *testing.T) {
	b := newBounds(t)
	access := b.channel()
	b.allowed(access, "echo a > file && cat file", "echo c > "+b.restricted+"/.tool", "cat "+b.account+"/auth.json /etc/hosts && ls /usr/bin >/dev/null",
		"git init -q . && git -c user.name=a -c user.email=a@b commit -q --allow-empty -m one")
	b.refused(access, "cat "+b.home+"/.gitconfig", "cat "+b.other+"/notes.txt", "ls "+b.root+"/workspaces", "ls /root", "ls /dev/pts", "echo a > /dev/shm/a",
		"cat "+b.root+"/.dsh/memories/notes.md", "cat "+b.root+"/.dsh/agents/sessions/other/journal.jsonl", "cat "+b.foreign+"/auth.json")
}

func TestAProgramThatMayOnlyLook(t *testing.T) {
	b := newBounds(t)
	access := b.owner()
	access.Look, access.Write = access.Write, nil
	b.allowed(access, "cat work.txt", "echo a > $TMPDIR/a")
	b.refused(access, "echo a > work.txt", "echo a > new", "rm work.txt", "echo a > $HOME/new")
}

// A task's folder can be named by a model, so a name that leads somewhere else
// must not widen what the task may do.
func TestFoldersThatWouldOpenTooMuchAreRefused(t *testing.T) {
	b := newBounds(t)
	if err := errors.Join(os.Symlink(b.root+"/.dsh", b.mine+"/link"), os.Symlink(b.other, b.mine+"/elsewhere")); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"/", "/root", b.root, b.root + "/.dsh", b.root + "/.dsh/memories", b.foreign, b.root + "/workspaces/../.dsh",
		b.mine + "/link", b.mine + "/link/memories", b.mine + "/elsewhere", b.mine + "/missing", "/proc", "/proc/self", "/dev", "/tmp", "/run", "/etc", "/usr/local", "relative"} {
		for _, look := range []bool{false, true} {
			access := b.owner()
			if look {
				access.Look = []string{folder}
			} else {
				access.Write = append(access.Write, folder)
			}
			if output, err := b.run(access, "echo started"); err == nil {
				t.Errorf("%s (only looking: %t) was given to a program: %s", folder, look, output)
			} else if failure := new(permission.Failure); !errors.As(err, failure) || failure.Code != "SANDBOX_UNAVAILABLE" {
				t.Errorf("%s: %v", folder, err)
			}
		}
	}
}

// The data folder can be mounted a second time under another name.
func TestMountsUnderAnotherNameAreRecognised(t *testing.T) {
	table := parseMounts(`1 0 0:1 / / rw - overlay overlay rw
2 1 0:2 / /proc rw - proc proc rw
3 1 8:1 /volumes/kami /root/harness rw - ext4 /dev/sda rw
4 1 8:1 /volumes/kami /backup/all rw - ext4 /dev/sda rw
5 1 8:1 /volumes/kami/.dsh/memories /mnt/notes rw - ext4 /dev/sda rw
6 1 8:1 /volumes /srv/with\040space rw - ext4 /dev/sda rw
7 1 8:1 /volumes/kami/workspaces /work rw - ext4 /dev/sda rw
8 1 8:1 /etc/hosts /etc/hosts rw - ext4 /dev/sda rw
9 1 8:2 /volumes/kami/.dsh /other rw - ext4 /dev/sdb rw
`)
	hidden := table.places("/root/harness/.dsh")
	for path, want := range map[string]bool{
		"/": true, "/root": true, "/root/harness": true, "/root/harness/.dsh/agents": true, "/backup": true, "/backup/all/.dsh": true, "/mnt": true,
		"/mnt/notes": true, "/srv": true, "/srv/with space/kami/.dsh/x": true,
		"/root/harness/workspaces": false, "/backup/all/workspaces": false, "/work": false, "/etc": false, "/usr": false, "/other": false, "/root/harness/.dsh2": false,
	} {
		if got := overlap(table.places(path), hidden); got != want {
			t.Errorf("%s reaches the hidden folder: %t, want %t", path, got, want)
		}
	}
}

func TestProgramGetsOnlyItsEnvironmentAndNoPrivileges(t *testing.T) {
	b := newBounds(t)
	t.Setenv("HOST_API_TOKEN", secret)
	program, err := confinedProgram(b.owner(), nil, "/usr/bin/env")
	if err != nil {
		t.Fatal(err)
	}
	output, err := program.output()
	if err != nil || output != "" {
		t.Fatalf("environment %q, %v", output, err)
	}
	// Read by the first process, because a rule names one process.
	program, err = confinedProgram(b.owner(), nil, "/bin/cat", "/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	if output, err = program.output(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"NoNewPrivs:\t1", "Seccomp:\t2"} {
		if !strings.Contains(output, want) {
			t.Errorf("status lacks %s", want)
		}
	}
	for line := range strings.Lines(output) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), ":\t")
		if !slices.Contains([]string{"CapEff", "CapPrm", "CapInh", "CapAmb"}, name) {
			continue
		}
		var held uint64
		if _, err := fmt.Sscanf(value, "%x", &held); err != nil || held&^keptCapabilities != 0 {
			t.Errorf("%s is %s", name, value)
		}
	}
}

func (p *Program) output() (string, error) {
	var output strings.Builder
	p.Stdout = &output
	if err := p.Start(); err != nil {
		return "", err
	}
	err := p.Wait()
	return output.String(), err
}

func TestAProgramThatCannotStartSaysWhy(t *testing.T) {
	b := newBounds(t)
	program, err := confinedProgram(b.owner(), nil, b.mine+"/missing")
	if err != nil {
		t.Fatal(err)
	}
	if err := program.Start(); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Fatal(err)
	}
	access := b.owner()
	access.Own = append(access.Own, b.root+"/gone")
	program, err = confinedProgram(access, nil, "/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	if err := program.Start(); err == nil || !strings.Contains(err.Error(), b.root+"/gone") {
		t.Fatal(err)
	}
	if _, err := confinedProgram(b.owner(), nil, "sh"); err == nil {
		t.Fatal("a program was accepted that PATH would have to find")
	}
}

func TestOlderKernelsAreRefusedWithTheVersionTheyNeed(t *testing.T) {
	for _, test := range []struct {
		abi   int
		errno unix.Errno
		says  string
	}{{0, unix.ENOSYS, "Linux 6.2 or newer"}, {0, unix.EOPNOTSUPP, "turned off"}, {1, 0, "Linux 6.2 or newer"}, {2, 0, "Linux 6.2 or newer"}, {3, 0, ""}, {4, 0, ""}, {9, 0, ""}} {
		err := checkLandlock(test.abi, test.errno, "5.15.0")
		if test.says == "" && err != nil || test.says != "" && (err == nil || !strings.Contains(err.Error(), test.says) || !strings.Contains(err.Error(), "5.15.0")) {
			t.Errorf("ABI %d, %v: %v", test.abi, test.errno, err)
		}
	}
	if err := SandboxSupport(); err != nil {
		t.Fatal(err)
	}
}

// What a kernel does not know must not be asked of it, and what it knows must be.
func TestLimitsFollowTheKernel(t *testing.T) {
	const device, sockets = unix.LANDLOCK_ACCESS_FS_IOCTL_DEV, unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	for _, test := range []struct {
		abi            int
		rights, scopes uint64
	}{{3, 0, 0}, {4, 0, 0}, {5, device, 0}, {6, device, 3}, {8, device, 3}, {9, device | sockets, 3}} {
		rights, scopes := landlockLimits(test.abi, true)
		if rights != uint64(landlockWrite|landlockRead)|test.rights || scopes != test.scopes {
			t.Errorf("ABI %d: rights %x, scopes %x", test.abi, rights, scopes)
		}
	}
	if rights, _ := landlockLimits(3, false); rights&landlockRead != 0 {
		t.Error("a shell that may read everything is limited in reading")
	}
}

// The shell of a session with other people can be bounded like a worker, and no
// permission mode widens it.
func TestBoundsHoldInEveryPermissionMode(t *testing.T) {
	b := newBounds(t)
	t.Setenv("HOST_API_TOKEN", secret)
	access := b.channel()
	shell := Executor{verified: true, bounds: &access, home: HomeEnvironment(b.restricted, nil, nil, os.Getenv("PATH"), ""), environment: []string{"SESSION=mine"}}
	for _, mode := range []permission.Mode{permission.ReadOnly, permission.WorkspaceWrite, permission.FullAccess} {
		ctx := permission.WithScope(t.Context(), permission.Scope{Mode: mode, Root: "/"})
		run := func(command string, want bool) {
			t.Helper()
			result, err := shell.Run(ctx, command, b.mine, 65536)
			if err != nil {
				t.Fatalf("%s: %s: %v", mode, command, err)
			}
			if (result.ExitCode == 0) != want || strings.Contains(result.Stdout, secret) {
				t.Errorf("%s: %s: %+v", mode, command, result)
			}
		}
		run("cat work.txt && test $SESSION = mine && test $HOME = "+b.restricted+" && echo a > $TMPDIR/a", true)
		run("env; true", true)
		run("echo a > new", mode != permission.ReadOnly)
		for _, file := range append(b.secrets(), b.home+"/.gitconfig", b.other+"/notes.txt", "/proc/1/environ", fmt.Sprintf("/proc/%d/environ", os.Getpid())) {
			run("cat "+file, false)
		}
	}
	access.Write = append(access.Write, b.root)
	if _, err := shell.Run(t.Context(), "true", b.mine, 65536); err == nil {
		t.Error("the shell ran although its bounds could not be set")
	}
}
