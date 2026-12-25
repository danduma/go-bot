//go:build linux

package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
	"kami/harness/permission"
	"kami/internal/agentfs"
)

const landlockWrite = unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR |
	unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
	unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK | unix.LANDLOCK_ACCESS_FS_MAKE_FIFO |
	unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK | unix.LANDLOCK_ACCESS_FS_MAKE_SYM | unix.LANDLOCK_ACCESS_FS_REFER |
	unix.LANDLOCK_ACCESS_FS_TRUNCATE

const landlockRead = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR

const landlockRuleNetPort = 2 // LANDLOCK_RULE_NET_PORT, which the unix package lacks

// Landlock covers truncating files since ABI 3. Without that a confined program
// could empty any file, so nothing confined runs on an older kernel.
const (
	landlockMinimum      = 3
	landlockMinimumLinux = "6.2"
)

// confinement is what the new process applies to itself before it becomes the program.
type confinement struct {
	Access
	// ReadAll is an ordinary command of Kami's. It may read everything outside
	// Hidden, and its permission mode limits only its writing.
	ReadAll bool `json:"readAll,omitempty"`
	// WriteAll is the full access mode: everything outside Hidden may be changed too.
	WriteAll bool `json:"writeAll,omitempty"`
}

// shellLimits are those of a permission mode, and of Kami's own records in all of them.
func shellLimits(scope permission.Scope, temp string, private *privateData) (confinement, error) {
	limits := confinement{ReadAll: true, WriteAll: !scope.Restricted()}
	if private != nil {
		limits.Hidden = []string{private.folder}
		limits.Read = private.paths(privateReadable)
		if limits.WriteAll {
			limits.Own = private.paths(privateEditable)
			limits.Connect = private.paths([]string{privateSocket})
		} else {
			limits.Read = append(limits.Read, private.paths(privateEditable)...)
		}
	}
	if scope.Mode != permission.WorkspaceWrite {
		return limits, nil
	}
	if !filepath.IsAbs(scope.Root) || scope.Root == "/" {
		return limits, errors.New("invalid writable workspace")
	}
	limits.Write = []string{scope.Root}
	if temp != "" {
		limits.Own = append(limits.Own, temp)
	}
	return limits, nil
}

func landlockVersion() (int, error) {
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	var name unix.Utsname
	_ = unix.Uname(&name)
	return int(abi), checkLandlock(int(abi), errno, unix.ByteSliceToString(name.Release[:]))
}

func checkLandlock(abi int, errno unix.Errno, release string) error {
	if errno == 0 && abi >= landlockMinimum {
		return nil
	}
	if errno == unix.EOPNOTSUPP {
		return fmt.Errorf("Landlock is turned off in this computer's Linux %s; Linux %s or newer with Landlock turned on is required", release, landlockMinimumLinux)
	}
	return fmt.Errorf("Linux %s or newer with Landlock is required; this computer runs Linux %s", landlockMinimumLinux, release)
}

// landlockLimits returns what this kernel can refuse, and the limits on abstract
// sockets and signals where it has them.
func landlockLimits(abi int, reads bool) (rights, scopes uint64) {
	rights = landlockWrite
	if reads {
		rights |= landlockRead
	}
	if abi >= 5 {
		rights |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	if abi >= 6 {
		scopes = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL
	}
	if abi >= 9 {
		rights |= unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	}
	return rights, scopes
}

func restrictThread(limits confinement) error {
	abi, err := landlockVersion()
	if err != nil {
		return err
	}
	rights, scopes := landlockLimits(abi, !limits.ReadAll || len(limits.Hidden) > 0)
	if limits.WriteAll {
		scopes = 0 // A command may stop or talk to what an earlier one started.
	}
	// Landlock limits TCP since ABI 4, by port and not by address.
	closePorts := abi >= 4 && !limits.ReadAll && !limits.Owner
	attr := [3]uint64{rights, 0, scopes}
	if closePorts {
		attr[1] = unix.LANDLOCK_ACCESS_NET_CONNECT_TCP
	}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return errno
	}
	defer unix.Close(int(fd))
	var rules []rule
	if limits.ReadAll {
		if rules, err = limits.shellRules(rights); err != nil {
			return err
		}
	} else if rules, err = limits.rules(rights); err != nil {
		return err
	}
	for _, sink := range []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/urandom", "/dev/random", "/dev/tty"} {
		rules = append(rules, rule{path: sink, access: rights & (unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE), found: true})
	}
	for _, rule := range rules {
		if err := rule.add(int(fd)); err != nil {
			if rule.found && (errors.Is(err, unix.ENOENT) || errors.Is(err, errMoved)) {
				continue
			}
			return fmt.Errorf("%s: %w", rule.path, err)
		}
	}
	if closePorts {
		if err := closeChosenPorts(int(fd)); err != nil {
			return err
		}
	}
	if !limits.ReadAll && !limits.Owner {
		if err := limits.handOver(); err != nil {
			return err
		}
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if !limits.ReadAll {
		if err := dropPrivileges(limits.Access); err != nil {
			return err
		}
	}
	_, _, errno = unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// fileRights are those that a rule for a single file can have.
const fileRights = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE

// shellRules are the rules of an ordinary command. Because a rule holds for all that
// lies below it, no command can make a new entry right beside a hidden folder or in
// the folders above it.
func (c confinement) shellRules(rights uint64) ([]rule, error) {
	mounts, err := readMounts()
	if err != nil {
		return nil, err
	}
	hidden := mounts.placesOf(c.Hidden)
	var out []rule
	open := func(path string, access uint64) {
		for _, r := range mounts.around(path, hidden) {
			if r.access = access; !r.folder {
				r.access &= fileRights
			}
			out = append(out, r)
		}
	}
	change := writable(rights)
	for _, path := range c.Write {
		if overlap(mounts.places(path), hidden) {
			open(path, change)
		} else {
			out = append(out, rule{path: path, access: change, folder: true})
		}
	}
	if c.WriteAll {
		change = rights
	}
	for _, path := range c.Own {
		access, folder := change, true
		if info, err := os.Lstat(path); err == nil && !info.IsDir() {
			access, folder = change&fileRights, false
		}
		out = append(out, rule{path: path, access: access, folder: folder, found: c.WriteAll})
	}
	if len(c.Hidden) == 0 {
		return out, nil
	}
	everywhere := uint64(landlockRead)
	if c.WriteAll {
		everywhere = rights
	}
	open("/", everywhere)
	// Names may be listed everywhere, so that ls and search work in the folders above
	// the hidden one. What is in a hidden file stays closed.
	out = append(out, rule{path: "/", access: unix.LANDLOCK_ACCESS_FS_READ_DIR, folder: true})
	for _, path := range c.Read {
		if info, err := os.Lstat(path); err == nil {
			seen := readRule(path, info.IsDir())
			seen.found = true
			out = append(out, seen)
		}
	}
	if connect := rights & unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX; connect != 0 {
		for _, path := range c.Connect {
			out = append(out, rule{path: path, access: connect, folder: true, found: true})
		}
	}
	return out, nil
}

// closeChosenPorts allows connecting to every port except those that the system
// hands out to programs that do not ask for a certain one. Chromium takes commands
// on such a port without a password, and the owner may be signed in there.
func closeChosenPorts(ruleset int) error {
	first, last := 32768, 60999
	if data, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range"); err == nil {
		if _, err := fmt.Sscan(string(data), &first, &last); err != nil {
			return fmt.Errorf("read the range of ports: %w", err)
		}
	}
	for port := range 1 << 16 {
		if port >= first && port <= last {
			continue
		}
		attr := [2]uint64{unix.LANDLOCK_ACCESS_NET_CONNECT_TCP, uint64(port)}
		if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), landlockRuleNetPort, uintptr(unsafe.Pointer(&attr)), 0, 0, 0); errno != 0 {
			return fmt.Errorf("allow port %d: %w", port, errno)
		}
	}
	return nil
}

// writable leaves out devices: a program confined to a folder must not make a
// disk appear in it.
func writable(rights uint64) uint64 {
	return rights &^ uint64(unix.LANDLOCK_ACCESS_FS_IOCTL_DEV|unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK|unix.LANDLOCK_ACCESS_FS_MAKE_CHAR)
}

var errMoved = errors.New("the path leads through a link")

func (r rule) add(ruleset int) error {
	flags := unix.O_PATH | unix.O_CLOEXEC | unix.O_NOFOLLOW
	if r.folder {
		flags |= unix.O_DIRECTORY
	}
	parent, err := unix.Open(r.path, flags, 0)
	if err != nil {
		return err
	}
	defer func() {
		if !r.keep {
			_ = unix.Close(parent)
		}
	}()
	if r.keep {
		if _, err := unix.FcntlInt(uintptr(parent), unix.F_SETFD, 0); err != nil {
			return err
		}
	}
	resolved, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", parent))
	if err != nil {
		return err
	}
	if resolved != filepath.Clean(r.path) {
		return errMoved
	}
	// landlock_path_beneath_attr is a packed u64 followed by a signed fd.
	attr := [3]uint32{}
	*(*uint64)(unsafe.Pointer(&attr[0])) = r.access
	attr[2] = uint32(parent)
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&attr)), 0, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

const sandboxRunner = "__kami_landlock"
const sandboxFailurePrefix = "[kami sandbox setup] "

// sandboxReport is where a program's process says why it could not start.
const sandboxReport = 3

type fileEffectResult struct {
	Error       string
	Denied      bool
	Unknown     bool
	Changed     bool
	NotObserved bool
}

func init() {
	if len(os.Args) < 2 || os.Args[1] != sandboxRunner {
		return
	}
	// The limits belong to one thread, which then becomes the program.
	runtime.LockOSThread()
	var limits confinement
	if len(os.Args) < 4 || json.Unmarshal([]byte(os.Args[3]), &limits) != nil {
		os.Exit(125)
	}
	action, arguments := os.Args[2], os.Args[4:]
	fail := func(err error) {
		if action == "program" {
			_, _ = os.NewFile(sandboxReport, "report").WriteString(err.Error())
		} else {
			fmt.Fprintln(os.Stderr, sandboxFailurePrefix+err.Error())
		}
		os.Exit(125)
	}
	// A folder or file that the Host had open would stay open beyond the limits.
	if err := unix.CloseRange(3, math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC); err != nil {
		fail(err)
	}
	if !limits.ReadAll {
		if err := errors.Join(endFirst(), giveWay(limits.Owner)); err != nil {
			fail(err)
		}
	}
	if err := restrictThread(limits); err != nil {
		fail(err)
	}
	environment := os.Environ()
	if !limits.ReadAll && !limits.Owner {
		environment = trustFolders(environment)
	}
	switch action {
	case "probe":
		os.Exit(0)
	case "shell":
		if len(arguments) != 1 {
			os.Exit(125)
		}
		fail(unix.Exec("/bin/sh", []string{"/bin/sh", "-c", arguments[0]}, environment))
	case "search":
		if len(arguments) == 0 {
			os.Exit(125)
		}
		fail(unix.Exec(arguments[0], arguments, environment))
	case "program":
		if len(arguments) == 0 {
			os.Exit(125)
		}
		if limits.Trial != nil {
			if err := handOverCreations(); err != nil {
				fail(err)
			}
		}
		err := unix.Exec(arguments[0], arguments, environment)
		if errors.Is(err, unix.EAGAIN) && !limits.Owner {
			err = fmt.Errorf("too many processes of tasks from channels are running, the limit is %d", SharedProcesses)
		}
		fail(fmt.Errorf("start %s: %w", arguments[0], err))
	case "mutate":
		var effect agentfs.FileEffect
		if err := json.NewDecoder(io.LimitReader(os.Stdin, 8<<20)).Decode(&effect); err != nil {
			os.Exit(125)
		}
		err := agentfs.ApplyFileEffect(context.Background(), effect)
		result := fileEffectResult{}
		if err != nil {
			result = fileEffectResult{Error: err.Error(), Denied: errors.Is(err, os.ErrPermission) || errors.Is(err, unix.EXDEV),
				Unknown: errors.Is(err, agentfs.ErrMutationOutcomeUnknown), Changed: errors.Is(err, agentfs.ErrChanged),
				NotObserved: errors.Is(err, agentfs.ErrNotObserved)}
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			os.Exit(125)
		}
		os.Exit(0)
	default:
		os.Exit(125)
	}
}

func sandboxCommand(ctx context.Context, action, temp string, private *privateData, extra ...string) (*exec.Cmd, error) {
	limits, err := shellLimits(permission.From(ctx), temp, private)
	if err != nil {
		return nil, sandboxUnavailable(err.Error())
	}
	cmd, err := sandboxRun(ctx, action, limits, extra...)
	if err != nil {
		return nil, err
	}
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
	return cmd, nil
}

// command prepares a search, which only reads.
func (p *privateData) command(ctx context.Context, binary string, arguments ...string) (*exec.Cmd, error) {
	path, err := exec.LookPath(binary)
	if err != nil {
		return nil, err
	}
	limits, err := shellLimits(permission.Scope{Mode: permission.ReadOnly}, "", p)
	if err != nil {
		return nil, err
	}
	cmd, err := sandboxRun(ctx, "search", limits, append([]string{path}, arguments...)...)
	if err != nil {
		return nil, err
	}
	cmd.Env = shellEnvironment()
	return cmd, nil
}

func probeSandbox(ctx context.Context) error {
	cmd, err := sandboxCommand(ctx, "probe", "", nil)
	if err != nil {
		return err
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		return sandboxUnavailable(string(output) + err.Error())
	}
	return nil
}

func confineMutation(ctx context.Context) context.Context {
	return agentfs.WithFileEffects(ctx, func(ctx context.Context, effect agentfs.FileEffect) error {
		cmd, err := sandboxCommand(ctx, "mutate", "", nil)
		if err != nil {
			return err
		}
		input, err := json.Marshal(effect)
		if err != nil {
			return err
		}
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		output, err := cmd.Output()
		if err != nil {
			if strings.HasPrefix(stderr.String(), sandboxFailurePrefix) {
				return sandboxUnavailable(strings.TrimSpace(stderr.String()))
			}
			return errors.Join(agentfs.ErrMutationOutcomeUnknown, err)
		}
		var result fileEffectResult
		if err := json.Unmarshal(output, &result); err != nil {
			return errors.Join(agentfs.ErrMutationOutcomeUnknown, err)
		}
		if result.Error == "" {
			return nil
		}
		err = errors.New(result.Error)
		switch {
		case result.Denied:
			return errors.Join(os.ErrPermission, err)
		case result.Unknown:
			return errors.Join(agentfs.ErrMutationOutcomeUnknown, err)
		case result.Changed:
			return errors.Join(agentfs.ErrChanged, err)
		case result.NotObserved:
			return errors.Join(agentfs.ErrNotObserved, err)
		default:
			return err
		}
	})
}
