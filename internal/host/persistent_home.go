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
	"kami/harness/clock"
	"kami/internal/durablefs"
	"kami/internal/executor"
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
	shared      bool     // other people work in it, as executor.SharedUser
	image       string   // the image's virtual environment
	python      string   // its virtual environment, empty if it could not be made
	problems    []string // what was wrong with it when the Host started, for Kami
	environment []string
}

type persistentHomes struct {
	owner, restricted hostHome
	imagePath         string   // PATH without the homes
	imageEnvironment  []string // for apt, whose scripts must not run programs from a home

	restoring sync.Mutex // held for as long as a restore runs
	mu        sync.Mutex
	status    map[string]restoreStatus // by debianRestore or a home's directory
}

// restoreStatus tells what is still missing. Kami reads it in its context.
type restoreStatus struct {
	kind     string // "Debian" or "Python"
	packages []string
	failure  string // why the last attempt failed
	giveUp   string // how the owner ends the attempts for good
	stopped  bool   // no further attempt until the Host starts again
}

// openPersistentHomes creates both homes and their Python environments. It does
// no network access, so it does not hold up the Host. Agents and people write to
// the homes, so nothing found there may keep the Host from starting: it is set
// aside or done without, and Kami is told.
func openPersistentHomes(ctx context.Context, root, image string) *persistentHomes {
	// The image names the owner's programs in PATH for `docker exec`. The
	// restricted home and the Host's own work must not get them.
	own := filepath.Join(root, ownerHome) + string(filepath.Separator)
	path := strings.Join(slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(entry string) bool {
		return strings.HasPrefix(entry, own)
	}), string(filepath.ListSeparator))
	nodePath := os.Getenv("NODE_PATH")
	h := &persistentHomes{
		owner:      hostHome{directory: filepath.Join(root, ownerHome), image: image},
		restricted: hostHome{directory: filepath.Join(root, restrictedHome), image: image, shared: true},
		imagePath:  path, status: map[string]restoreStatus{},
	}
	h.imageEnvironment = toolEnvironment([]string{"HOME=/root", "PATH=" + path})
	open := func(home *hostHome, after []string) {
		if err := home.folder(filepath.Join(home.directory, ".local", "bin")); err != nil {
			home.problem("Programs you install now may be lost, because their folder could not be prepared: " + err.Error())
		}
		var first []string
		if err := home.openPython(ctx, path); err != nil {
			home.problem("Python packages you install now are lost at the next update of Kami, because their folder could not be prepared: " + err.Error())
		} else {
			first = []string{filepath.Join(home.python, "bin")}
		}
		home.environment = executor.HomeEnvironment(home.directory, first, after, path, nodePath)
	}
	var wait sync.WaitGroup
	// The wrappers in this folder use the owner's accounts, so a restricted
	// session does not get it.
	wait.Go(func() { open(&h.owner, []string{filepath.Join(root, ".dsh", "agents", "bin")}) })
	wait.Go(func() { open(&h.restricted, nil) })
	wait.Wait()
	if err := h.owner.openPackageList(); err != nil {
		h.owner.problem("Debian packages you install now are lost at the next update of Kami, because their list could not be prepared: " + err.Error())
	}
	return h
}

func (h *hostHome) problem(text string) {
	slog.Error("prepare lasting home", "home", h.directory, "problem", text)
	h.problems = append(h.problems, text)
}

// openPackageList makes the folder where the apt hook records packages. The hook
// does nothing without it.
func (h *hostHome) openPackageList() error {
	list := filepath.Join(h.directory, packageList)
	if err := h.folder(filepath.Dir(list)); err != nil {
		return err
	}
	err := h.within(list, func(root *os.Root, name string) error {
		info, err := root.Stat(name)
		if err == nil && !info.Mode().IsRegular() {
			err = errors.New("not a file")
		}
		return err
	})
	if err == nil || !h.exists(list) {
		return nil
	}
	_, err = h.setAside(list)
	return err
}

// folder makes sure that path, which is in the home, is a folder. Anything else
// on the way to it is set aside.
func (h *hostHome) folder(path string) error {
	root := filepath.Dir(h.directory)
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	current := root
	for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		if h.usable(current) {
			continue
		}
		if _, err := h.setAside(current); err != nil {
			return err
		}
	}
	return durablefs.EnsureDirectory(path)
}

// usable reports whether a folder is at path or can be made there. A link may
// lead to a folder that the previous container had and this one has not, or out of
// the home to one where the Host must not write what belongs here.
func (h *hostHome) usable(path string) bool {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return true
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	root, rootErr := filepath.EvalSymlinks(filepath.Dir(h.directory))
	real, err := filepath.EvalSymlinks(path)
	if rootErr != nil || err != nil {
		return false
	}
	relative, err := filepath.Rel(filepath.Join(root, filepath.Base(h.directory)), real)
	return err == nil && filepath.IsLocal(relative)
}

// setAside renames what is at path, tells Kami and returns the new name. The
// Host never deletes what it did not make.
func (h *hostHome) setAside(path string) (string, error) {
	name := path + ".set-aside-" + clock.Now().UTC().Format("20060102-150405")
	target := name
	for count := 2; ; count++ {
		if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
			break
		}
		target = fmt.Sprintf("%s-%d", name, count)
	}
	if err := os.Rename(path, target); err != nil {
		return "", err
	}
	h.problem(path + " was damaged or in the way of what Kami needs there. It is now " + target + " and nothing in it was deleted.")
	return target, nil
}

// adopt makes the owner's home the Host's own. PATH stays the image's, so that a
// program the owner installed never replaces one that the Host itself runs.
// Shells, plugins and MCP servers get the owner's PATH when they start.
func (h *persistentHomes) adopt() error {
	err := os.Setenv("HOME", h.owner.directory)
	if h.imagePath != "" {
		err = errors.Join(err, os.Setenv("PATH", h.imagePath))
	}
	return err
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
		return output.String(), fmt.Errorf("%s: %w: %s", filepath.Base(name), err, lastLines(output.String()+failure.String(), 4))
	}
	return output.String(), nil
}

func lastLines(text string, count int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(lines[max(0, len(lines)-count):], "\n")
}

// openPython sets the home's environment for the image's Python version. pip
// installs into it, and a .pth file makes the image's packages importable. An
// environment of another version stays, and its packages are installed again by
// the restore.
func (h *hostHome) openPython(ctx context.Context, path string) error {
	sites, err := filepath.Glob(filepath.Join(h.image, "lib", "python*", "site-packages"))
	if err != nil {
		return err
	}
	if len(sites) != 1 {
		return fmt.Errorf("expected one Python version in %s, found %d", h.image, len(sites))
	}
	local := filepath.Join(h.directory, ".local")
	if err := h.folder(local); err != nil {
		return err
	}
	p := pythonHome{home: h, imageSite: sites[0], version: strings.TrimPrefix(filepath.Base(filepath.Dir(sites[0])), "python")}
	p.venv = filepath.Join(local, "venv-"+p.version)
	p.site = filepath.Join(p.venv, "lib", "python"+p.version, "site-packages")
	p.environment = []string{"HOME=" + h.directory, "PATH=" + path}
	if h.usable(p.venv) && p.finished() {
		h.python = p.venv
		return nil
	}
	_, missing := os.Lstat(p.venv)
	if h.usable(p.venv) {
		if err = p.create(ctx, ""); err == nil {
			h.python = p.venv
			return nil
		}
	}
	if missing != nil || ctx.Err() != nil {
		return errors.Join(err, ctx.Err())
	}
	// Something in the old environment is in the way. Its packages are installed
	// again in a new one.
	told := len(h.problems)
	old, err := h.setAside(p.venv)
	if err != nil {
		return err
	}
	if err := p.create(ctx, filepath.Join(old, "lib", "python"+p.version, "site-packages")); err != nil {
		// The fault is elsewhere, such as a full disk. Undo, or every start would
		// leave another copy.
		h.problems = h.problems[:told]
		return errors.Join(err, os.RemoveAll(p.venv), os.Rename(old, p.venv))
	}
	h.python = p.venv
	return nil
}

// pythonHome is the environment of one Python version in a home.
type pythonHome struct {
	home               *hostHome
	imageSite, version string
	venv, site         string
	environment        []string
}

// finished relies on the link, which create writes last.
func (p pythonHome) finished() bool {
	content, err := p.home.read(filepath.Join(p.site, pythonLink))
	if err != nil || string(content) != p.imageSite+"\n" {
		return false
	}
	_, err = exec.LookPath(filepath.Join(p.venv, "bin", "python3"))
	return err == nil
}

// create makes or completes the environment. Its restore will install the
// packages of old, if given, and of the newest other version.
func (p pythonHome) create(ctx context.Context, old string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	fresh := !p.home.exists(filepath.Join(p.site, pythonLink))
	work, err := p.home.work(p.environment)
	if err != nil {
		return err
	}
	defer work.close()
	// The image's pip is used through the link, so none is copied.
	imagePython := filepath.Join(p.home.image, "bin", "python3")
	if _, err := work.run(ctx, imagePython, "-I", "-m", "venv", "--without-pip", p.venv); err != nil {
		return err
	}
	// venv keeps what was there before, so this may still be another program.
	python := filepath.Join(p.venv, "bin", "python3")
	want, err := filepath.EvalSymlinks(imagePython)
	if err != nil {
		return err
	}
	if got, err := filepath.EvalSymlinks(python); err != nil || got != want {
		return fmt.Errorf("%s is not the image's Python", python)
	}
	for _, name := range []string{"pip", "pip3", "pip" + p.version} {
		script := "#!" + python + "\nimport sys\nfrom pip._internal.cli.main import main\nsys.exit(main())\n"
		path := filepath.Join(p.venv, "bin", name)
		kept := p.home.within(path, func(root *os.Root, name string) error { _, err := root.Stat(name); return err })
		if kept == nil && !fresh {
			continue // The user may have installed a newer pip.
		}
		// Renamed into place, so a link or pipe there is replaced, not followed.
		if err := p.home.write(path, script, 0o755); err != nil {
			return err
		}
	}
	if fresh {
		// An earlier attempt may have written the marker and gone no further.
		sources := p.pending(p.venv)
		for _, site := range []string{old, previousPython(filepath.Dir(p.venv), p.version)} {
			if site == "" {
				continue
			}
			// That environment may itself still wait for packages of an older one.
			for _, source := range append([]string{site}, p.pending(filepath.Join(site, "..", "..", ".."))...) {
				if !slices.Contains(sources, source) {
					sources = append(sources, source)
				}
			}
		}
		if len(sources) > 0 {
			if err := p.home.write(filepath.Join(p.venv, pythonSource), strings.Join(sources, "\n")+"\n", 0o600); err != nil {
				return err
			}
		}
	}
	return p.home.write(filepath.Join(p.site, pythonLink), p.imageSite+"\n", 0o600)
}

// pending does without a list that cannot be read, because the environment is
// useful all the same.
func (p pythonHome) pending(venv string) []string {
	sources, err := p.home.pendingSources(venv)
	if err != nil {
		p.home.problem("Python packages from before an earlier update of Kami may be missing, because the list of them could not be read: " + err.Error())
	}
	return sources
}

// pendingSources lists the site-packages folders whose packages venv still has
// to install, the newest first.
func (h *hostHome) pendingSources(venv string) ([]string, error) {
	data, err := h.read(filepath.Join(venv, pythonSource))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return strings.FieldsFunc(string(data), func(c rune) bool { return c == '\n' }), err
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

// Names go to apt as arguments, so nothing in the list may look like an option or a
// path, which could name a local package. apt removes a package if a "-" follows its
// name. See restoreDebian for patterns.
var debianName = regexp.MustCompile(`^[a-z0-9]([a-z0-9+.-]*[a-z0-9+.])?(:[a-z0-9]+)?$`)

// listedPackages reads the list as leniently as the apt hook does, because
// people edit it by hand.
func listedPackages(text string) []string {
	var names []string
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		line, _, _ = strings.Cut(line, "#")
		names = append(names, strings.Fields(line)...)
	}
	return names
}

func (h *persistentHomes) missingDebian(ctx context.Context) ([]string, error) {
	data, err := h.owner.read(filepath.Join(h.owner.directory, packageList))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, name := range listedPackages(string(data)) {
		if !debianName.MatchString(name) {
			slog.Warn("skip an invalid package name", "name", name)
			continue
		}
		output, err := runTool(ctx, h.imageEnvironment, "/usr/bin/dpkg-query", "-W", "-f=${db:Status-Status}\n", name)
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
	status := restoreStatus{kind: "Debian", packages: missing, giveUp: "delete its line from " + filepath.Join(h.owner.directory, packageList)}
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
		// apt would take a name that no package has, such as "lib.+", as a pattern.
		options := []string{"-q", "-o", "Dir::State::lists=" + lists, "-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache=", "-o", "APT::Cmd::Pattern-Only=true"}
		_, err := runTool(ctx, environment, "/usr/bin/apt-get", append(options, arguments...)...)
		return err
	}
	// Without --no-remove, apt may repair a conflict by removing what the owner
	// has. With it, such a repair fails and Kami is told.
	install := func(arguments ...string) error {
		return apt(append([]string{"install", "-y", "--no-remove", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}, arguments...)...)
	}
	// Finish what a stopped container left half configured. This fails while the
	// user's own apt command holds the lock; that command then does the same.
	if _, err := runTool(ctx, environment, "/usr/bin/dpkg", "--configure", "-a"); err != nil && ctx.Err() == nil {
		slog.Info("could not finish an interrupted installation yet", "error", err)
	}
	if err := apt("update", "-o", "APT::Update::Error-Mode=any"); err != nil {
		return status, err
	}
	// A container stopped while dpkg unpacked has packages without the ones they
	// need. dpkg cannot finish those, and apt installs nothing before they are
	// repaired.
	if err := install("--fix-broken"); err != nil {
		return status, fmt.Errorf("repair an interrupted installation: %w", err)
	}
	if err = install(append([]string{"--"}, missing...)...); err != nil && len(missing) > 1 && ctx.Err() == nil {
		// One package that no longer exists must not keep the others away.
		failures := []error{}
		for _, name := range missing {
			failures = append(failures, install("--", name))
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
	marker := filepath.Join(home.python, pythonSource)
	status := restoreStatus{kind: "Python", giveUp: "delete " + marker + ", which ends it for all of them"}
	if home.python == "" {
		return status, nil // openPersistentHomes reported it.
	}
	sources, err := home.pendingSources(home.python)
	if err != nil || len(sources) == 0 {
		return status, err
	}
	work, err := home.work(home.environment)
	if err != nil {
		return status, err
	}
	defer work.close()
	// Reading needs nothing of the home's Python. Installing does, because the
	// programs it makes name the Python that ran pip.
	pip := func(python string, arguments ...string) (string, error) {
		return work.run(ctx, python, append([]string{"-I", "-m", "pip", "--disable-pip-version-check", "--no-input"}, arguments...)...)
	}
	list := func(site string) ([]string, error) {
		output, err := pip(filepath.Join(home.image, "bin", "python3"), "freeze", "--path", site)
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
	sites, _ := filepath.Glob(filepath.Join(home.python, "lib", "python*", "site-packages"))
	if len(sites) != 1 {
		return status, errors.New("the Python environment is incomplete")
	}
	present, err := list(sites[0])
	if err != nil {
		return status, err
	}
	// What was installed later, in any version, is the newer choice.
	have := map[string]bool{}
	for _, line := range present {
		have[pythonName(line)] = true
	}
	var wanted []string
	for _, source := range sources {
		lines, err := list(source)
		if err != nil {
			return status, err
		}
		for _, line := range lines {
			if name := pythonName(line); !have[name] {
				have[name] = true
				wanted = append(wanted, line)
			}
		}
	}
	if len(wanted) == 0 {
		return status, home.remove(marker)
	}
	status.packages = pythonNames(wanted)
	h.setStatus(home.directory, status)
	slog.Info("installing earlier Python packages again", "home", home.directory, "packages", status.packages)
	install := func(lines ...string) error {
		const name = "requirements.txt"
		if err := work.access.WriteFile(work.folder, name, []byte(strings.Join(lines, "\n")+"\n")); err != nil {
			return err
		}
		_, err := pip(filepath.Join(home.python, "bin", "python3"), "install", "--quiet", "--requirement", filepath.Join(work.folder, name))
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
	return status, home.remove(marker)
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
		}
		if status.stopped && (owner || name != debianRestore) {
			text += " To give up on a package, " + status.giveUp + "."
		}
		parts = append(parts, text)
	}
	return strings.Join(append(parts, home.problems...), "\n")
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
