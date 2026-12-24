package host

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"kami/harness/agent"
	"kami/internal/durablefs"
	"kami/internal/executor"
	"kami/internal/localstate"
	"kami/internal/sessionmeta"
)

// The image is replaced on every update, the data volume is not. Shells, plugins
// and CLIs therefore work in a home on the volume, and what they install lands
// there: npm and pip packages directly, Debian packages as a list that a new
// container installs again.
const (
	ownerHome      = "home"
	restrictedHome = "home-restricted" // for sessions that other people take part in
	imagePython    = "/opt/agent-venv" // holds the Python packages of the image
	packageList    = ".packages/apt.txt"

	debianRestore = "apt"
	pythonLink    = "kami-image.pth"
	pythonSource  = "kami-reinstall-from"
)

// restoreDelays are the pauses between attempts. After the last attempt the next
// Host start tries again. They wait for real downloads, so they use real time.
var restoreDelays = []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// hostHome is one home on the volume.
type hostHome struct {
	directory   string
	python      string // its virtual environment, empty if it could not be made
	pythonError error
	environment []string
}

type persistentHomes struct {
	owner, restricted hostHome
	imageEnvironment  []string // for apt, which must not run programs from a home

	restoring sync.Mutex // held for as long as a restore runs
	mu        sync.Mutex
	status    map[string]restoreStatus // by debianRestore or a home's directory
}

// restoreStatus tells what is still missing. Kami reads it in its context.
type restoreStatus struct {
	kind     string // "Debian" or "Python"
	packages []string
	failure  string // why the last attempt failed
	stopped  bool   // no further attempt until the Host starts again
}

// openPersistentHomes creates both homes and their Python environments. It does
// no network access, so it does not hold up the Host.
func openPersistentHomes(ctx context.Context, root, image string) (*persistentHomes, error) {
	// The image names the owner's programs in PATH for `docker exec`. The
	// restricted home must not get them.
	own := filepath.Join(root, ownerHome) + string(filepath.Separator)
	path := strings.Join(slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(entry string) bool {
		return strings.HasPrefix(entry, own)
	}), string(filepath.ListSeparator))
	nodePath := os.Getenv("NODE_PATH")
	h := &persistentHomes{status: map[string]restoreStatus{}}
	h.imageEnvironment = toolEnvironment([]string{"HOME=/root", "PATH=" + path})
	open := func(name string, after []string) (hostHome, error) {
		home := hostHome{directory: filepath.Join(root, name)}
		if err := durablefs.EnsureDirectory(filepath.Join(home.directory, ".local", "bin")); err != nil {
			return home, err
		}
		var first []string
		home.python, home.pythonError = openPythonHome(ctx, home.directory, image, path)
		if home.pythonError != nil {
			slog.Error("prepare lasting Python environment", "home", home.directory, "error", home.pythonError)
		} else {
			first = []string{filepath.Join(home.python, "bin")}
		}
		home.environment = executor.HomeEnvironment(home.directory, first, after, path, nodePath)
		return home, nil
	}
	var ownerErr, restrictedErr error
	var wait sync.WaitGroup
	// The wrappers in this folder use the owner's accounts, so a restricted
	// session does not get it.
	wait.Go(func() {
		h.owner, ownerErr = open(ownerHome, []string{filepath.Join(root, ".dsh", "agents", "bin")})
	})
	wait.Go(func() { h.restricted, restrictedErr = open(restrictedHome, nil) })
	wait.Wait()
	if err := errors.Join(ownerErr, restrictedErr); err != nil {
		return nil, err
	}
	// The apt hook records packages only where this folder exists.
	return h, durablefs.EnsureDirectory(filepath.Dir(filepath.Join(h.owner.directory, packageList)))
}

// adopt makes the owner's home the Host's own, so plugins and MCP servers that
// it starts find what was installed there.
func (h *persistentHomes) adopt() error {
	for _, variable := range h.owner.environment {
		name, value, _ := strings.Cut(variable, "=")
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	return nil
}

// environment returns the variables of a session's home.
func (h *persistentHomes) environment(owner bool) []string {
	if owner {
		return h.owner.environment
	}
	return h.restricted.environment
}

// toolEnvironment is for programs the Host runs itself. They get no Host secrets.
func toolEnvironment(extra []string) []string {
	var out []string
	for _, name := range []string{"LANG", "TMPDIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			out = append(out, name+"="+value)
		}
	}
	return append(out, extra...)
}

func runTool(ctx context.Context, environment []string, name string, arguments ...string) (string, error) {
	command := exec.CommandContext(ctx, name, arguments...)
	command.Env = environment
	command.Dir = "/"
	// apt and pip start children, so stopping must reach the whole group.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGTERM) }
	command.WaitDelay = 5 * time.Second
	var output, failure bytes.Buffer
	command.Stdout, command.Stderr = &output, &failure
	err := command.Run()
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	if err != nil {
		return output.String(), fmt.Errorf("%s: %w: %s", filepath.Base(name), err, lastLines(failure.String()+output.String(), 4))
	}
	return output.String(), nil
}

func lastLines(text string, count int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(lines[max(0, len(lines)-count):], "\n")
}

// openPythonHome returns the home's environment for the image's Python version.
// pip installs into it, and a .pth file makes the image's packages importable.
// An environment of another version stays, and its packages are installed again
// by the restore.
func openPythonHome(ctx context.Context, home, image, path string) (string, error) {
	sites, err := filepath.Glob(filepath.Join(image, "lib", "python*", "site-packages"))
	if err != nil {
		return "", err
	}
	if len(sites) != 1 {
		return "", fmt.Errorf("expected one Python version in %s, found %d", image, len(sites))
	}
	version := strings.TrimPrefix(filepath.Base(filepath.Dir(sites[0])), "python")
	venv := filepath.Join(home, ".local", "venv-"+version)
	site := filepath.Join(venv, "lib", "python"+version, "site-packages")
	link := filepath.Join(site, pythonLink)
	// The link is written last, so it also marks a finished environment.
	content, linkErr := os.ReadFile(link)
	_, pythonErr := os.Stat(filepath.Join(venv, "bin", "python3"))
	if linkErr == nil && pythonErr == nil && string(content) == sites[0]+"\n" {
		return venv, nil
	}
	fresh := errors.Is(linkErr, os.ErrNotExist)
	// The image's pip is used through the link, so none is copied.
	if _, err := runTool(ctx, toolEnvironment([]string{"HOME=" + home, "PATH=" + path}), filepath.Join(image, "bin", "python3"), "-m", "venv", "--without-pip", venv); err != nil {
		return "", err
	}
	for _, name := range []string{"pip", "pip3", "pip" + version} {
		script := "#!" + filepath.Join(venv, "bin", "python3") + "\nimport sys\nfrom pip._internal.cli.main import main\nsys.exit(main())\n"
		file, err := os.OpenFile(filepath.Join(venv, "bin", name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
		if errors.Is(err, os.ErrExist) {
			continue // The user may have installed a newer pip.
		}
		if err == nil {
			_, err = file.WriteString(script)
			err = errors.Join(err, file.Close())
		}
		if err != nil {
			return "", err
		}
	}
	if fresh {
		if previous := previousPython(filepath.Dir(venv), version); previous != "" {
			if err := localstate.WritePrivate(filepath.Join(venv, pythonSource), []byte(previous+"\n")); err != nil {
				return "", err
			}
		}
	}
	return venv, localstate.WritePrivate(link, []byte(sites[0]+"\n"))
}

// previousPython finds the newest environment of another Python version.
func previousPython(local, version string) string {
	found, _ := filepath.Glob(filepath.Join(local, "venv-*", "lib", "python*", "site-packages", pythonLink))
	number := func(link string) []int {
		var parts []int
		for part := range strings.SplitSeq(strings.TrimPrefix(filepath.Base(filepath.Dir(filepath.Dir(link))), "python"), ".") {
			value, _ := strconv.Atoi(part)
			parts = append(parts, value)
		}
		return parts
	}
	found = slices.DeleteFunc(found, func(link string) bool {
		return filepath.Base(filepath.Dir(filepath.Dir(link))) == "python"+version
	})
	if len(found) == 0 {
		return ""
	}
	return filepath.Dir(slices.MaxFunc(found, func(a, b string) int { return slices.Compare(number(a), number(b)) }))
}

// restore installs what the previous image had and this one lacks. It returns
// when nothing is missing, when every attempt failed or when ctx ends. A second
// call while one is running does nothing.
func (h *persistentHomes) restore(ctx context.Context) {
	if !h.restoring.TryLock() {
		return
	}
	defer h.restoring.Unlock()
	jobs := map[string]func(context.Context) (restoreStatus, error){
		debianRestore:          h.restoreDebian,
		h.owner.directory:      func(ctx context.Context) (restoreStatus, error) { return h.restorePython(ctx, h.owner) },
		h.restricted.directory: func(ctx context.Context) (restoreStatus, error) { return h.restorePython(ctx, h.restricted) },
	}
	var wait sync.WaitGroup
	for name, job := range jobs {
		wait.Go(func() { h.repeat(ctx, name, job) })
	}
	wait.Wait()
}

func (h *persistentHomes) repeat(ctx context.Context, name string, job func(context.Context) (restoreStatus, error)) {
	for attempt := 0; ; attempt++ {
		status, err := job(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			h.setStatus(name, restoreStatus{})
			return
		}
		status.failure = err.Error()
		status.stopped = attempt == len(restoreDelays)
		h.setStatus(name, status)
		slog.Warn("install earlier packages again", "kind", name, "attempt", attempt+1, "packages", status.packages, "last", status.stopped, "error", err)
		if status.stopped {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(restoreDelays[attempt]):
		}
	}
}

func (h *persistentHomes) setStatus(name string, status restoreStatus) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if status.kind == "" {
		delete(h.status, name)
		return
	}
	h.status[name] = status
}

// Names go to apt as arguments, so nothing in the list may look like an option.
var debianName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*(:[a-z0-9]+)?$`)

func (h *persistentHomes) missingDebian(ctx context.Context) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(h.owner.directory, packageList))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var missing []string
	for name := range strings.FieldsSeq(string(data)) {
		if !debianName.MatchString(name) {
			slog.Warn("skip an invalid package name", "name", name)
			continue
		}
		output, err := runTool(ctx, h.imageEnvironment, "dpkg-query", "-W", "-f=${db:Status-Status}\n", name)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// An unknown package is an error for dpkg-query and simply missing here.
		if err != nil || !slices.Contains(strings.Fields(output), "installed") {
			missing = append(missing, name)
		}
	}
	return missing, nil
}

// restoreDebian never changes the list: only the apt hook does, for commands
// that the user runs. See build/apt.
func (h *persistentHomes) restoreDebian(ctx context.Context) (restoreStatus, error) {
	missing, err := h.missingDebian(ctx)
	status := restoreStatus{kind: "Debian", packages: missing}
	if err != nil || len(missing) == 0 {
		return status, err
	}
	h.setStatus(debianRestore, status)
	slog.Info("installing earlier Debian packages again", "packages", missing)
	environment := append(slices.Clone(h.imageEnvironment), "DEBIAN_FRONTEND=noninteractive", "KAMI_APT_RESTORE=1")
	// `apt update` does not wait for another one, so the restore keeps its own
	// package lists and never makes the user's `apt update` fail.
	lists := "/var/lib/kami/apt-lists"
	if err := os.MkdirAll(filepath.Join(lists, "partial"), 0o755); err != nil {
		return status, err
	}
	apt := func(arguments ...string) error {
		options := []string{"-q", "-o", "Dir::State::lists=" + lists, "-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache="}
		_, err := runTool(ctx, environment, "apt-get", append(options, arguments...)...)
		return err
	}
	install := func(names ...string) error {
		return apt(append([]string{"install", "-y", "--no-remove", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "--"}, names...)...)
	}
	// Finish what a stopped container left half configured. This fails while the
	// user's own apt command holds the lock; that command then does the same.
	if _, err := runTool(ctx, environment, "dpkg", "--configure", "-a"); err != nil && ctx.Err() == nil {
		slog.Info("could not finish an interrupted installation yet", "error", err)
	}
	if err := apt("update", "-o", "APT::Update::Error-Mode=any"); err != nil {
		return status, err
	}
	if err = install(missing...); err != nil && len(missing) > 1 && ctx.Err() == nil {
		// One package that no longer exists must not keep the others away.
		failures := []error{}
		for _, name := range missing {
			failures = append(failures, install(name))
		}
		err = errors.Join(failures...)
	}
	remaining, checkErr := h.missingDebian(ctx)
	if checkErr != nil {
		return status, checkErr
	}
	status.packages = remaining
	if len(remaining) == 0 {
		slog.Info("earlier Debian packages are installed again", "packages", missing)
		return status, nil
	}
	return status, cmp.Or(err, errors.New("apt finished without installing them"))
}

// restorePython installs the packages of the previous Python version.
func (h *persistentHomes) restorePython(ctx context.Context, home hostHome) (restoreStatus, error) {
	status := restoreStatus{kind: "Python"}
	if home.python == "" {
		return status, nil // openPersistentHomes reported it.
	}
	marker := filepath.Join(home.python, pythonSource)
	source, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return status, nil
	}
	if err != nil {
		return status, err
	}
	python := filepath.Join(home.python, "bin", "python3")
	environment := toolEnvironment(home.environment)
	pip := func(arguments ...string) (string, error) {
		return runTool(ctx, environment, python, append([]string{"-m", "pip", "--disable-pip-version-check", "--no-input"}, arguments...)...)
	}
	list := func(site string) ([]string, error) {
		output, err := pip("freeze", "--path", site)
		if err != nil {
			return nil, err
		}
		var lines []string
		for line := range strings.Lines(output) {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
				lines = append(lines, line)
			}
		}
		return lines, nil
	}
	wanted, err := list(strings.TrimSpace(string(source)))
	if err != nil {
		return status, err
	}
	sites, _ := filepath.Glob(filepath.Join(home.python, "lib", "python*", "site-packages"))
	if len(sites) != 1 {
		return status, errors.New("the Python environment is incomplete")
	}
	present, err := list(sites[0])
	if err != nil {
		return status, err
	}
	// What was installed since then, in any version, is the newer choice.
	have := map[string]bool{}
	for _, line := range present {
		have[pythonName(line)] = true
	}
	wanted = slices.DeleteFunc(wanted, func(line string) bool { return have[pythonName(line)] })
	if len(wanted) == 0 {
		return status, os.Remove(marker)
	}
	status.packages = pythonNames(wanted)
	h.setStatus(home.directory, status)
	slog.Info("installing earlier Python packages again", "home", home.directory, "packages", status.packages)
	install := func(lines ...string) error {
		file, err := os.CreateTemp("", "kami-requirements-*.txt")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		_, err = file.WriteString(strings.Join(lines, "\n") + "\n")
		if err = errors.Join(err, file.Close()); err != nil {
			return err
		}
		_, err = pip("install", "--quiet", "--requirement", file.Name())
		return err
	}
	if install(wanted...) != nil && ctx.Err() == nil {
		var failed []string
		var failures []error
		for _, line := range wanted {
			err := install(line)
			// The exact version may not exist for the new Python.
			if name, _, pinned := strings.Cut(line, "=="); err != nil && pinned && ctx.Err() == nil {
				err = install(name)
			}
			if err != nil {
				failed, failures = append(failed, line), append(failures, err)
			}
		}
		if len(failed) > 0 {
			status.packages = pythonNames(failed)
			return status, errors.Join(failures...)
		}
	}
	if ctx.Err() != nil {
		return status, ctx.Err()
	}
	slog.Info("earlier Python packages are installed again", "home", home.directory, "packages", status.packages)
	return status, os.Remove(marker)
}

// pythonName returns the package a line of `pip freeze` is about.
func pythonName(line string) string {
	name, _, _ := strings.Cut(line, "==")
	name, _, _ = strings.Cut(name, " @ ")
	if _, egg, ok := strings.Cut(line, "#egg="); ok {
		name = egg
	}
	return strings.ToLower(strings.NewReplacer("_", "-", ".", "-").Replace(strings.TrimSpace(name)))
}

func pythonNames(lines []string) []string {
	names := make([]string, len(lines))
	for i, line := range lines {
		names[i] = pythonName(line)
	}
	return names
}

// notice tells Kami which programs are missing for now, and why. It is empty
// when everything is in place.
func (h *persistentHomes) notice(owner bool) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	home := h.restricted
	if owner {
		home = h.owner
	}
	var parts []string
	for _, name := range []string{debianRestore, home.directory} {
		status, ok := h.status[name]
		if !ok {
			continue
		}
		text := "Kami was updated, and " + status.kind + " packages that were installed on this computer before may be missing."
		if len(status.packages) > 0 {
			text = fmt.Sprintf("Kami was updated, and these %s packages that were installed on this computer before are missing until they are installed again: %s.", status.kind, strings.Join(status.packages, ", "))
		}
		switch {
		case status.stopped:
			text += " All attempts failed. The next one is at the next start of this computer; you can also install them yourself."
		case status.failure != "":
			text += " The last attempt failed and another one follows by itself."
		default:
			text += " That is running in the background now."
		}
		if status.failure != "" {
			text += " Error: " + strings.ToValidUTF8(status.failure[:min(len(status.failure), 800)], "")
		}
		if name == debianRestore {
			text += " Another apt command waits up to five minutes for its turn."
			if status.stopped && owner {
				text += " To give up on a package, delete its line from " + filepath.Join(home.directory, packageList) + "."
			}
		}
		parts = append(parts, text)
	}
	if home.pythonError != nil {
		parts = append(parts, "Python packages you install now are lost at the next update of Kami, because their folder could not be prepared: "+home.pythonError.Error())
	}
	return strings.Join(parts, "\n")
}

// sections is the notice as part of a session's context.
func (h *persistentHomes) sections(owner bool) []agent.RuntimeContextSection {
	text := h.notice(owner)
	if text == "" {
		return nil
	}
	return []agent.RuntimeContextSection{{Name: "installed-tools", Text: text, Source: "builtin:session-context"}}
}

// ownsSession reports whether only the owner takes part in a session: a personal
// one, or the owner's private chat with Kami in a messaging app. Every other
// session, and one whose owner cannot be read, gets the restricted home.
func ownsSession(metadata *sessionmeta.Store, hosts *channelHosts, id string) bool {
	record, err := metadata.Read(id)
	if err != nil {
		return false
	}
	channel, shared := strings.CutPrefix(record.OwnerScope, "channel:")
	if !shared {
		return record.OwnerScope == "personal"
	}
	if hosts == nil {
		return false
	}
	ch, err := hosts.service.Channel(channel)
	return err == nil && ch.Owner
}
