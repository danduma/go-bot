package cliagents

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"kami/internal/cliagents/driver"
	"kami/internal/durablefs"
)

// A version is made in the staging folder, tried there, and only then renamed to
// installs/<cli>/<version>. So whatever has a version's name is whole and has worked
// once. agents.json says which one is in use, and one write of it changes that. The
// power can fail between any two steps and the version in use still works.

// Event tells the rest of Kami what happens to a CLI. The names are those in the
// plan: agent.install.* for the first version, agent.update.* for later ones.
type Event struct {
	Name     string `json:"name"`
	CLI      CLI    `json:"cli"`
	Version  string `json:"version,omitempty"`
	Previous string `json:"previous,omitempty"` // in use before
	Failure  string `json:"failure,omitempty"`  // in the words of the program that failed
}

// InstallOptions are what Installs needs from the Host.
type InstallOptions struct {
	Folders  Folders
	Store    *Store
	Programs driver.Programs
	Client   *http.Client // for versions and downloads
	Registry string       // of npm
	// NPM is the command that runs npm: Node and npm's main file, both by their full
	// path. A program called npm or node in a home is not used.
	NPM  []string
	Tell func(Event) // may be nil
}

// The image has these.
var (
	imageNPM     = []string{"/usr/local/bin/node", "/usr/local/lib/node_modules/npm/bin/npm-cli.js"}
	npmsRegistry = "https://registry.npmjs.org"
)

// Installs keeps the CLIs installed and up to date.
type Installs struct {
	InstallOptions
	life   context.Context // work that several callers wait for ends with this
	end    context.CancelFunc
	timing timing
	checks map[CLI]func(context.Context, driver.Environment) error

	mu       sync.Mutex
	closed   bool
	jobs     map[CLI]*job
	working  sync.WaitGroup
	running  map[release]int // processes of each version
	doubtful map[release]int // how often a version failed for a reason that may be ours
}

type release struct {
	cli     CLI
	version string
}

type job struct {
	asked   bool
	done    chan struct{}
	version string
	err     error
}

// timing holds waits for real downloads and programs, so it is in real time.
type timing struct {
	first, every, retry time.Duration // of the update loop
	install             time.Duration // for npm, which gives up by itself when nothing arrives
	stall               time.Duration // without a byte of our own downloads
	check               time.Duration // for a program to start and answer
	room                uint64        // bytes that must be free
}

var usualTiming = timing{
	first: time.Minute, every: 6 * time.Hour, retry: 15 * time.Minute,
	install: 30 * time.Minute, stall: time.Minute, check: time.Minute,
	// The largest CLI takes 500 MB and its download 290 MB; see docs/agents.md.
	room: 1536 << 20,
}

// attempts is how often a version may fail for a reason that may be ours.
const attempts = 3

// OpenInstalls puts right what a crash left behind. Call Close to end its work.
func OpenInstalls(ctx context.Context, o InstallOptions) (*Installs, error) {
	if o.NPM == nil {
		o.NPM = imageNPM
	}
	if o.Registry == "" {
		o.Registry = npmsRegistry
	}
	if o.Client == nil {
		o.Client = http.DefaultClient
	}
	if o.Tell == nil {
		o.Tell = func(Event) {}
	}
	i := &Installs{InstallOptions: o, timing: usualTiming, jobs: map[CLI]*job{}, running: map[release]int{}, doubtful: map[release]int{},
		checks: map[CLI]func(context.Context, driver.Environment) error{
			Codex: driver.CheckCodex, Claude: driver.CheckClaude, Agy: driver.CheckACP, OpenCode: driver.CheckOpenCode,
		}}
	i.life, i.end = context.WithCancel(ctx)
	for _, folder := range []string{o.Folders.Installs(), o.Folders.staging()} {
		if err := durablefs.EnsureDirectory(folder); err != nil {
			return nil, err
		}
	}
	state, err := o.Store.Read()
	if err != nil {
		return nil, err
	}
	for cli := range state.Installed {
		if _, err := SpecOf(cli); err != nil {
			continue // of a newer Kami
		}
		if _, err := i.settled(cli); err != nil {
			return nil, err
		}
	}
	return i, nil
}

// Close stops an installation that is running and waits for it. The next one starts
// it again.
func (i *Installs) Close() {
	i.mu.Lock()
	i.closed = true
	i.mu.Unlock()
	i.end()
	i.working.Wait()
}

// Install makes sure that a CLI is installed and returns its version. It is for the
// first account of a CLI; the loop keeps it current afterwards. Callers at the same
// time share one installation, which goes on if one of them stops waiting.
func (i *Installs) Install(ctx context.Context, cli CLI) (string, error) {
	for {
		installed, err := i.settled(cli)
		if err != nil || installed.Version != "" {
			return installed.Version, err
		}
		version, asked, err := i.renew(ctx, cli, true)
		if asked || ctx.Err() != nil || version != "" {
			return version, err
		}
		// The loop's attempt was under way, and that one passes over held versions.
	}
}

// Update looks for a newer version now and installs it. It returns the version in
// use, also when that stays the old one because of an error.
func (i *Installs) Update(ctx context.Context, cli CLI) (string, error) {
	version, _, err := i.renew(ctx, cli, false)
	return version, err
}

// renew does the work once for all who ask meanwhile. asked tells whether it was done
// for somebody who has no version at all and asked for one.
func (i *Installs) renew(ctx context.Context, cli CLI, asked bool) (string, bool, error) {
	spec, err := SpecOf(cli)
	if err != nil {
		return "", asked, err
	}
	i.mu.Lock()
	j := i.jobs[cli]
	if i.closed {
		i.mu.Unlock()
		return "", asked, context.Canceled
	}
	if j == nil {
		j = &job{asked: asked, done: make(chan struct{})}
		i.jobs[cli] = j
		i.working.Go(func() {
			j.version, j.err = i.install(i.life, spec, asked)
			i.mu.Lock()
			delete(i.jobs, cli)
			i.mu.Unlock()
			close(j.done)
		})
	}
	i.mu.Unlock()
	select {
	case <-j.done:
		return j.version, j.asked, j.err
	case <-ctx.Done():
		return "", asked, ctx.Err()
	}
}

// install brings a CLI to its latest version and returns the one in use.
func (i *Installs) install(ctx context.Context, spec Spec, asked bool) (string, error) {
	stage := i.Folders.staging(string(spec.ID))
	if err := durablefs.EnsureDirectory(stage); err != nil {
		return "", err
	}
	// Two Hosts can have the data folder for a moment while one replaces the other.
	unlock, err := lockFile(ctx, filepath.Join(stage, "lock"))
	if err != nil {
		return "", err
	}
	defer unlock()
	installed, err := i.settled(spec.ID)
	if err != nil {
		return "", err
	}
	// What a crash left, which also takes up room.
	s := staging{new: filepath.Join(stage, "new"), work: filepath.Join(stage, "work"), cache: filepath.Join(stage, "cache"), old: filepath.Join(stage, "old")}
	if err := errors.Join(os.RemoveAll(s.new), os.RemoveAll(s.work), os.RemoveAll(s.old), os.RemoveAll(filepath.Join(stage, "gone"))); err != nil {
		return installed.Version, err
	}

	latest, err := i.latest(ctx, spec)
	if err != nil {
		return installed.Version, unreachable{passing{fmt.Errorf("look for the latest version of %s: %w", spec.Name, err)}}
	}
	if latest.Version == installed.Version {
		return installed.Version, nil
	}
	first := installed.Version == ""
	if slices.Contains(installed.Held, latest.Version) && !(first && asked) {
		if first {
			return "", fmt.Errorf("%s %s did not work here, and there is no newer version yet", spec.Name, latest.Version)
		}
		return installed.Version, nil
	}
	tell := func(what, failure string) {
		event := Event{Name: "agent.update." + what, CLI: spec.ID, Version: latest.Version, Previous: installed.Version, Failure: failure}
		if first && what != "held" && what != "found" {
			event.Name = "agent.install." + what
		}
		slog.Info(event.Name, "cli", event.CLI, "version", event.Version, "previous", event.Previous, "failure", event.Failure)
		i.Tell(event)
	}
	if !first {
		tell("found", "")
	}
	tell("started", "")
	err = i.fetch(ctx, spec, latest, s)
	if err == nil {
		err = i.adopt(spec, latest.Version, installed.Version)
	}
	if ctx.Err() != nil {
		return installed.Version, ctx.Err() // It says nothing about the version.
	}
	if err != nil {
		tell("failed", err.Error())
		if i.toBlame(release{spec.ID, latest.Version}, err) {
			if holdErr := i.hold(spec.ID, latest.Version); holdErr != nil {
				return installed.Version, errors.Join(err, holdErr)
			}
			tell("held", err.Error())
			err = errors.Join(err, os.RemoveAll(s.cache))
		}
		_ = errors.Join(os.RemoveAll(s.new), os.RemoveAll(s.work))
		return installed.Version, fmt.Errorf("install %s %s: %w", spec.Name, latest.Version, err)
	}
	tell("completed", "")
	// The cache only helps to go on after a failure, and is as large as the CLI. A
	// later version also must not depend on what the scripts of this one left there.
	if err := errors.Join(os.RemoveAll(s.cache), os.RemoveAll(s.work), i.prune(spec.ID, s.old)); err != nil {
		slog.Warn("remove what an installation no longer needs", "cli", spec.ID, "error", err)
	}
	return latest.Version, nil
}

// fetch makes installs/<cli>/<version>, unless it is there.
func (i *Installs) fetch(ctx context.Context, spec Spec, latest latest, s staging) error {
	final := i.Folders.Install(spec.ID, latest.Version)
	if i.works(spec, latest.Version) {
		return nil // The power failed before it was put to use, or the vendor went back to it.
	}
	if err := i.enoughRoom(); err != nil {
		return err
	}
	if err := errors.Join(os.MkdirAll(s.new, 0o755), os.MkdirAll(s.work, 0o700), os.MkdirAll(s.cache, 0o700)); err != nil {
		return passing{err}
	}
	var err error
	if spec.Manifest != "" {
		err = i.download(ctx, latest, s)
	} else {
		err = i.runNPM(ctx, spec, latest, s)
	}
	if err != nil {
		return err
	}
	// From here on nothing may change it, not even what the scripts left running or
	// another program of the same user.
	if err := seal(s.new); err != nil {
		return passing{fmt.Errorf("take over the files: %w", err)}
	}
	err = runnable(spec, s.new)
	if err == nil {
		err = i.try(ctx, spec, s)
	}
	if err != nil {
		if roomErr := i.enoughRoom(); roomErr != nil {
			return roomErr
		}
		if part := spec.part[runtime.GOARCH]; part != "" && !exists(filepath.Join(s.new, "node_modules", part)) {
			// The vendors publish it some minutes after the rest, and a broken
			// download has the same effect.
			return passing{fmt.Errorf("npm could not get %s %s yet: %w", part, latest.Version, err)}
		}
		return err
	}
	// Something under this name that does not work can only be from another computer.
	if err := i.setAside(spec.ID, latest.Version, s.old); err != nil {
		return passing{err}
	}
	if err := durablefs.EnsureDirectory(filepath.Dir(final)); err != nil {
		return passing{err}
	}
	if err := os.Rename(s.new, final); err != nil {
		return passing{err}
	}
	return passed(durablefs.SyncDirectory(filepath.Dir(final)))
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// adopt puts a version to use, unless something else has been put to use meanwhile.
func (i *Installs) adopt(spec Spec, version, before string) error {
	_, err := i.Store.Update(func(state *State) error {
		installed := state.Installed[spec.ID]
		if installed.Version != before {
			return fmt.Errorf("%s changed to version %s meanwhile", spec.Name, installed.Version)
		}
		installed.Version, installed.Previous = version, before
		installed.Held = slices.DeleteFunc(slices.Clone(installed.Held), func(held string) bool { return held == version })
		state.Installed[spec.ID] = installed
		return nil
	})
	if err != nil {
		return passing{err}
	}
	i.point(spec.ID, version)
	return nil
}

// ErrNoOther means that there is no other version to go back to.
var ErrNoOther = errors.New("there is no other working version to go back to")

// Hold is for a version that installed but fails at work. It goes back to the one
// before and keeps the updates from coming back to this one. If version is not the
// one in use, nothing changes: an old process says nothing about a newer version.
// Hold returns the version in use afterwards.
func (i *Installs) Hold(cli CLI, version string) (string, error) {
	spec, err := SpecOf(cli)
	if err != nil {
		return "", err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	changed := false
	state, err := i.Store.Update(func(state *State) error {
		installed := state.Installed[cli]
		if installed.Version != version {
			return nil
		}
		if installed.Previous == "" || slices.Contains(installed.Held, installed.Previous) || !i.works(spec, installed.Previous) {
			return ErrNoOther
		}
		// Previous keeps this one on disk, for Release.
		installed.Version, installed.Previous = installed.Previous, version
		installed.Held = held(installed.Held, version)
		state.Installed[cli] = installed
		changed = true
		return nil
	})
	if errors.Is(err, ErrNoOther) {
		return version, fmt.Errorf("%s %s: %w", spec.Name, version, ErrNoOther)
	}
	if err != nil {
		return "", err
	}
	now := state.Installed[cli].Version
	if changed {
		i.point(cli, now)
		i.report(Event{Name: "agent.update.held", CLI: cli, Version: version, Previous: now})
	}
	return now, nil
}

// Release takes back a Hold, because the version before failed in the same way. If
// nothing newer has come since, the released version is used again.
func (i *Installs) Release(cli CLI, version string) (string, error) {
	spec, err := SpecOf(cli)
	if err != nil {
		return "", err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	before := ""
	state, err := i.Store.Update(func(state *State) error {
		installed := state.Installed[cli]
		if !slices.Contains(installed.Held, version) {
			return nil
		}
		installed.Held = slices.DeleteFunc(slices.Clone(installed.Held), func(held string) bool { return held == version })
		if installed.Previous == version && i.works(spec, version) {
			before = installed.Version
			installed.Version, installed.Previous = version, installed.Version
		}
		state.Installed[cli] = installed
		return nil
	})
	if err != nil {
		return "", err
	}
	now := state.Installed[cli].Version
	if before != "" {
		i.point(cli, now)
		i.report(Event{Name: "agent.update.completed", CLI: cli, Version: now, Previous: before})
	}
	return now, nil
}

func (i *Installs) report(event Event) {
	slog.Info(event.Name, "cli", event.CLI, "version", event.Version, "previous", event.Previous)
	i.Tell(event)
}

// hold only marks a version that was never put to use.
func (i *Installs) hold(cli CLI, version string) error {
	_, err := i.Store.Update(func(state *State) error {
		installed := state.Installed[cli]
		installed.Held = held(installed.Held, version)
		state.Installed[cli] = installed
		return nil
	})
	return err
}

// held adds a version. Only the last few can ever be offered again.
func held(versions []string, version string) []string {
	versions = append(slices.DeleteFunc(slices.Clone(versions), func(held string) bool { return held == version }), version)
	return versions[max(0, len(versions)-10):]
}

// Use is a version that a process runs from. It stays on disk until Done.
type Use struct {
	Version string
	cli     CLI
	from    *Installs
	once    sync.Once
}

// Use returns the version that a new process of a CLI should be started from.
func (i *Installs) Use(cli CLI) (*Use, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	installed, err := i.settledLocked(cli)
	if err != nil {
		return nil, err
	}
	if installed.Version == "" {
		return nil, fmt.Errorf("%s is not installed", cli)
	}
	i.running[release{cli, installed.Version}]++
	return &Use{Version: installed.Version, cli: cli, from: i}, nil
}

// Outdated reports whether another version is in use by now. A process should then be
// closed and opened again before its next turn, unless a command still runs in it.
func (u *Use) Outdated() bool {
	state, err := u.from.Store.Read()
	return err == nil && state.Installed[u.cli].Version != u.Version
}

// Done says that the process has ended.
func (u *Use) Done() {
	u.once.Do(func() {
		i := u.from
		i.mu.Lock()
		this := release{u.cli, u.Version}
		if i.running[this]--; i.running[this] == 0 {
			delete(i.running, this)
		}
		start := u.Outdated() && !i.closed && i.jobs[u.cli] == nil
		if start {
			i.working.Add(1)
		}
		i.mu.Unlock()
		if start {
			// Hundreds of megabytes; the session need not wait for it.
			go func() {
				defer i.working.Done()
				if err := i.prune(u.cli, i.Folders.staging(string(u.cli), "gone")); err != nil {
					slog.Warn("remove an old version", "cli", u.cli, "error", err)
				}
			}()
		}
	})
}

// prune removes all versions but the one in use, the one before and those that a
// process still runs from.
func (i *Installs) prune(cli CLI, old string) error {
	i.mu.Lock()
	state, err := i.Store.Read()
	if err != nil {
		i.mu.Unlock()
		return err
	}
	installed := state.Installed[cli]
	entries, err := os.ReadDir(i.Folders.Install(cli, ""))
	for _, entry := range entries {
		version := entry.Name()
		if !entry.IsDir() || version == installed.Version || version == installed.Previous || i.running[release{cli, version}] > 0 {
			continue
		}
		err = errors.Join(err, i.setAside(cli, version, old))
	}
	i.mu.Unlock()
	return errors.Join(err, os.RemoveAll(old))
}

// setAside takes the name from a version at once. Deleting it in place would leave
// half a version under that name if the power failed.
func (i *Installs) setAside(cli CLI, version, old string) error {
	folder := i.Folders.Install(cli, version)
	if !exists(folder) {
		return nil
	}
	if err := durablefs.EnsureDirectory(old); err != nil {
		return err
	}
	place, err := os.MkdirTemp(old, "")
	if err != nil {
		return err
	}
	return errors.Join(os.Rename(folder, filepath.Join(place, version)), durablefs.SyncDirectory(filepath.Dir(folder)))
}

// settled returns what is installed. If the version in use is not there, as in a
// backup from a computer of another kind, it goes back to the one before or to none,
// and then the next update installs it again.
func (i *Installs) settled(cli CLI) (Installed, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.settledLocked(cli)
}

func (i *Installs) settledLocked(cli CLI) (Installed, error) {
	spec, err := SpecOf(cli)
	if err != nil {
		return Installed{}, err
	}
	state, err := i.Store.Read()
	if err != nil {
		return Installed{}, err
	}
	installed := state.Installed[cli]
	if installed.Version != "" && !i.works(spec, installed.Version) {
		slog.Error("an installed agent is damaged", "cli", cli, "version", installed.Version)
		state, err = i.Store.Update(func(state *State) error {
			damaged := state.Installed[cli]
			if damaged.Version, damaged.Previous = damaged.Previous, ""; damaged.Version != "" && !i.works(spec, damaged.Version) {
				damaged.Version = ""
			}
			state.Installed[cli] = damaged
			return nil
		})
		if err != nil {
			return Installed{}, err
		}
		installed = state.Installed[cli]
	}
	if installed.Version != "" {
		i.point(cli, installed.Version)
	}
	return installed, nil
}

// point makes installs/<cli>/current lead to the version in use. It is for people who
// look; Kami itself goes by agents.json, so a failure here changes nothing for it.
func (i *Installs) point(cli CLI, version string) {
	link := i.Folders.Install(cli, "current")
	if now, err := os.Readlink(link); err == nil && now == version {
		return
	}
	temporary := link + "-" + version
	_ = os.Remove(temporary)
	if err := errors.Join(os.Symlink(version, temporary), os.Rename(temporary, link)); err != nil {
		slog.Warn("set the link to the current version", "cli", cli, "error", err)
	}
}

// works reports whether a version is on disk and can run on this computer.
func (i *Installs) works(spec Spec, version string) bool {
	return runnable(spec, i.Folders.Install(spec.ID, version)) == nil
}

var machines = map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}

func runnable(spec Spec, folder string) error {
	program, err := spec.Program("", runtime.GOARCH)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(program) // follows no link that leads out
	if err != nil {
		return fmt.Errorf("the program is missing: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a program", program)
	}
	// An owner's task can change modes, though not what is in the files.
	if mode := info.Mode().Perm(); mode&0o555 != 0o555 {
		if err := root.Chmod(program, mode|0o555); err != nil {
			return err
		}
	}
	file, err := root.Open(program)
	if err != nil {
		return err
	}
	defer file.Close()
	if binary, err := elf.NewFile(file); err == nil && binary.Machine != machines[runtime.GOARCH] {
		return fmt.Errorf("%s is for another kind of computer (%s)", program, binary.Machine)
	}
	return nil
}

func (i *Installs) enoughRoom() error {
	var disk unix.Statfs_t
	if err := unix.Statfs(i.Folders.staging(), &disk); err != nil {
		return passing{err}
	}
	if free := disk.Bavail * uint64(disk.Bsize); free < i.timing.room {
		return passing{fmt.Errorf("the disk is too full: %d MB are free and %d MB are needed", free>>20, i.timing.room>>20)}
	}
	return nil
}

// passing is a failure that says nothing about the version: the network, the disk, or
// npm, which gives the same answer for a broken line and a broken script.
type passing struct{ error }

func (p passing) Unwrap() error { return p.error }

// unreachable is a passing failure to find out what the latest version is.
type unreachable struct{ error }

func (u unreachable) Unwrap() error { return u.error }

func passed(err error) error {
	if err == nil {
		return nil
	}
	return passing{err}
}

// doubt is a failure that may be the version's or ours: a program that took too long
// on a busy computer, or one that the kernel ended for its memory.
type doubt struct{ error }

func (d doubt) Unwrap() error { return d.error }

// toBlame decides whether a version is held.
func (i *Installs) toBlame(r release, err error) bool {
	if errors.As(err, new(passing)) {
		return false
	}
	if !errors.As(err, new(doubt)) {
		return true
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.doubtful[r]++
	return i.doubtful[r] >= attempts
}

// wanted lists the CLIs that somebody uses.
func (i *Installs) wanted() ([]CLI, error) {
	state, err := i.Store.Read()
	if err != nil {
		return nil, err
	}
	clis := map[CLI]bool{}
	for cli := range state.Installed {
		clis[cli] = true
	}
	for _, account := range state.Accounts {
		clis[account.CLI] = true
	}
	return slices.DeleteFunc(slices.Sorted(maps.Keys(clis)), func(cli CLI) bool { _, err := SpecOf(cli); return err != nil }), nil
}
