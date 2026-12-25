package cliagents

import (
	"cmp"
	"context"
	"crypto/rand"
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

	"golang.org/x/mod/semver"
	"golang.org/x/sys/unix"
	"kami/harness/clock"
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
	Previous string `json:"previous,omitempty"` // in use before, and still if Version failed
	Failure  string `json:"failure,omitempty"`  // in the words of the program that failed
}

// InstallOptions are what Installs needs from the Host.
type InstallOptions struct {
	Folders  Folders
	Store    *Store
	Programs driver.Programs
	Client   *http.Client // for versions and downloads; nil is the usual one
	Tell     func(Event)  // may be nil
}

// Installs keeps the CLIs installed and up to date.
type Installs struct {
	InstallOptions
	life   context.Context // work that several callers wait for ends with this
	end    context.CancelFunc
	timing timing
	checks map[CLI]func(context.Context, driver.Environment) error

	mu      sync.Mutex
	closed  bool
	jobs    map[CLI]*job
	working sync.WaitGroup
	pacing  map[CLI]pacing // of the update loop

	// trying lets one version be tried at a time. Each may take much memory.
	trying sync.Mutex
}

type job struct {
	asked   bool
	done    chan struct{}
	version string
	err     error
}

// timing holds waits for real downloads and programs, so it is in real time.
type timing struct {
	look, every, retry time.Duration // of the update loop
	stall              time.Duration // in which a download must get on by pace bytes
	pace               int64
	check              time.Duration // for a program to start and answer
	crash              time.Duration // before a version is tried again during which the Host ended
	room               uint64        // bytes that must be free
}

var usualTiming = timing{
	look: time.Minute, every: 6 * time.Hour, retry: 15 * time.Minute,
	// 1 MB in a minute is a seventh of a slow line of 1 Mbit/s. The largest download
	// takes less than three hours at that pace.
	stall: time.Minute, pace: 1 << 20,
	check: time.Minute, crash: 6 * time.Hour,
	// The largest CLI takes 417 MB and its download 158 MB; see docs/agents.md.
	room: 1 << 30,
}

// keptFree is the part of timing.room that stays free while an archive is unpacked and
// while a version is tried.
const keptFree = 4

// attempts is how often a version may fail for a reason that may be ours.
const attempts = 3

// OpenInstalls puts right what a crash left behind. Call Close to end its work.
func OpenInstalls(ctx context.Context, o InstallOptions) (*Installs, error) {
	if o.Client == nil {
		o.Client = http.DefaultClient
	}
	if o.Tell == nil {
		o.Tell = func(Event) {}
	}
	// What a vendor sends over plain http, anybody on the way can change.
	client := *o.Client
	client.CheckRedirect = func(request *http.Request, before []*http.Request) error {
		if request.URL.Scheme != "https" {
			return fmt.Errorf("the vendor leads to %s, which is not safe", request.URL.Redacted())
		}
		if len(before) >= 10 {
			return errors.New("the vendor leads to more than 10 other addresses")
		}
		return nil
	}
	o.Client = &client
	i := &Installs{InstallOptions: o, timing: usualTiming, jobs: map[CLI]*job{}, pacing: map[CLI]pacing{},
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
	j, err := i.start(cli, asked)
	if err != nil {
		return "", asked, err
	}
	select {
	case <-j.done:
		return j.version, j.asked, j.err
	case <-ctx.Done():
		return "", asked, ctx.Err()
	}
}

// start begins the work, or returns what is under way.
func (i *Installs) start(cli CLI, asked bool) (*job, error) {
	spec, err := SpecOf(cli)
	if err != nil {
		return nil, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil, context.Canceled
	}
	if j := i.jobs[cli]; j != nil {
		return j, nil
	}
	j := &job{asked: asked, done: make(chan struct{})}
	i.jobs[cli] = j
	i.working.Go(func() {
		j.version, j.err = i.install(i.life, spec, asked)
		i.mu.Lock()
		i.paceLocked(cli, j.err)
		delete(i.jobs, cli)
		i.mu.Unlock()
		close(j.done)
	})
	return j, nil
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
	s := staging{new: filepath.Join(stage, "new"), work: filepath.Join(stage, "work"), old: filepath.Join(stage, "old")}
	if err := errors.Join(os.RemoveAll(s.new), os.RemoveAll(s.work), os.RemoveAll(s.old), os.RemoveAll(filepath.Join(stage, "gone"))); err != nil {
		return installed.Version, err
	}

	latest, err := i.latest(ctx, spec)
	if err != nil {
		return installed.Version, unreachable{passing{fmt.Errorf("look for the latest version of %s: %w", spec.Name, err)}}
	}
	// The power may have failed before the last update had removed the oldest version.
	tidy := func() {
		if err := errors.Join(os.RemoveAll(s.work), i.prune(spec.ID, s.old)); err != nil {
			slog.Warn("remove what an installation no longer needs", "cli", spec.ID, "error", err)
		}
	}
	if latest.Version == installed.Version {
		tidy()
		return installed.Version, nil
	}
	first := installed.Version == ""
	if slices.Contains(installed.Held, latest.Version) && !(first && asked) {
		if first {
			return "", fmt.Errorf("%s %s did not work here, and there is no newer version yet", spec.Name, latest.Version)
		}
		tidy()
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
	if trial := installed.Trial; trial != nil && trial.Version == latest.Version && trial.Begun != nil && i.damaged(spec, latest.Version) {
		// The Host ended while it tried this version, which may be why.
		err := fmt.Errorf("Kami ended while it tried %s %s", spec.Name, latest.Version)
		if trial.Failures >= attempts {
			if err := i.hold(spec.ID, latest.Version); err != nil {
				return installed.Version, err
			}
			tell("held", err.Error())
			return installed.Version, err
		}
		if since := clock.Now().Sub(*trial.Begun); !asked && since >= 0 && since < i.timing.crash {
			return installed.Version, passing{fmt.Errorf("%w; it tries again in %s", err, (i.timing.crash - since).Round(time.Minute))}
		}
	}
	if !first {
		tell("found", "")
	}
	tell("started", "")
	err = i.fetch(ctx, spec, latest, installed.Version, s)
	if err == nil {
		err = i.adopt(spec, latest.Version, installed.Version)
	}
	if ctx.Err() != nil {
		_, _ = i.settle(spec.ID, latest.Version, passing{ctx.Err()})
		return installed.Version, ctx.Err() // It says nothing about the version.
	}
	if err != nil {
		tell("failed", err.Error())
		held, settleErr := i.settle(spec.ID, latest.Version, err)
		if settleErr != nil {
			return installed.Version, errors.Join(err, settleErr)
		}
		if held {
			tell("held", err.Error())
		}
		_ = errors.Join(os.RemoveAll(s.new), os.RemoveAll(s.work))
		return installed.Version, fmt.Errorf("install %s %s: %w", spec.Name, latest.Version, err)
	}
	tell("completed", "")
	tidy()
	return latest.Version, nil
}

// fetch makes installs/<cli>/<version>, unless it is there.
func (i *Installs) fetch(ctx context.Context, spec Spec, latest latest, inUse string, s staging) error {
	final := i.Folders.Install(spec.ID, latest.Version)
	switch err := i.runnable(spec, latest.Version); {
	case err == nil:
		return nil // The power failed before it was put to use, or the vendor went back to it.
	case !errors.As(err, new(damage)):
		return passing{err}
	}
	if err := i.enoughRoom(i.timing.room); err != nil {
		return err
	}
	if err := errors.Join(os.MkdirAll(s.new, 0o755), os.MkdirAll(s.work, 0o700)); err != nil {
		return passing{err}
	}
	if err := i.download(ctx, latest, s); err != nil {
		return err
	}
	if err := seal(s.new); err != nil {
		return passing{fmt.Errorf("take over the files: %w", err)}
	}
	// It takes as much room as the CLI, which now has to start.
	if err := os.Remove(filepath.Join(s.work, "download")); err != nil {
		return passing{err}
	}
	err := runnable(spec, s.new)
	if err == nil {
		err = i.try(ctx, spec, latest, inUse, s)
	}
	if err != nil {
		// A program that finds no room for its own files can fail in any way.
		return cmp.Or(i.enoughRoom(i.timing.room/10), err)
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
	unlock, err := i.lockUses(spec.ID)
	if err != nil {
		return err
	}
	defer unlock()
	_, err = i.Store.Update(func(state *State) error {
		installed := state.Installed[spec.ID]
		if installed.Version != before {
			return fmt.Errorf("%s changed to version %s meanwhile", spec.Name, installed.Version)
		}
		installed.Version, installed.Previous, installed.Trial = version, before, nil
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

// Hold is for a version that installed but fails at work. It goes back to the last one
// that completed a run or, if there is none, to the one before, and keeps the updates
// from coming back to this one. If version is not the one in use, nothing changes: an
// old process says nothing about a newer version. Hold returns the version in use
// afterwards.
func (i *Installs) Hold(cli CLI, version string) (string, error) {
	spec, err := SpecOf(cli)
	if err != nil {
		return "", err
	}
	changed := false
	state, err := i.Store.Update(func(state *State) error {
		installed := state.Installed[cli]
		if installed.Version != version {
			return nil
		}
		other := i.goesBackTo(spec, installed)
		if other == "" {
			return ErrNoOther
		}
		// Previous keeps this one on disk, for Release.
		installed.Version, installed.Previous = other, version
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
	before := ""
	state, err := i.Store.Update(func(state *State) error {
		installed := state.Installed[cli]
		if !slices.Contains(installed.Held, version) {
			return nil
		}
		installed.Held = slices.DeleteFunc(slices.Clone(installed.Held), func(held string) bool { return held == version })
		if installed.Previous == version && !i.damaged(spec, version) {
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

// goesBackTo is where Hold goes: never to a version that is held itself.
func (i *Installs) goesBackTo(spec Spec, installed Installed) string {
	if other := i.other(spec, installed); !slices.Contains(installed.Held, other) {
		return other
	}
	return ""
}

// other is the version to go back to: one that completed a run, if there is one.
// A held one is the last choice.
func (i *Installs) other(spec Spec, installed Installed) string {
	held := ""
	for _, version := range []string{installed.Worked, installed.Previous} {
		switch {
		case version == "" || version == installed.Version || i.damaged(spec, version):
		case !slices.Contains(installed.Held, version):
			return version
		case held == "":
			held = version
		}
	}
	return held
}

// hold only marks a version that was never put to use.
func (i *Installs) hold(cli CLI, version string) error {
	_, err := i.Store.Update(func(state *State) error {
		installed := state.Installed[cli]
		installed.Held, installed.Trial = held(installed.Held, version), nil
		state.Installed[cli] = installed
		return nil
	})
	return err
}

// begin saves that a version is about to be tried. That counts as a failure until it
// is known to be none.
func (i *Installs) begin(cli CLI, version string) error {
	_, err := i.Store.Update(func(state *State) error {
		installed := state.Installed[cli]
		trial, now := trialOf(installed, version), clock.Now().UTC()
		trial.Failures++
		trial.Begun = &now
		installed.Trial = &trial
		state.Installed[cli] = installed
		return nil
	})
	return err
}

func trialOf(installed Installed, version string) Trial {
	if installed.Trial != nil && installed.Trial.Version == version {
		return *installed.Trial
	}
	return Trial{Version: version}
}

// settle saves what a failure says about a version, and whether it is held for it.
func (i *Installs) settle(cli CLI, version string, failure error) (bool, error) {
	hold := false
	_, err := i.Store.Update(func(state *State) error {
		installed := state.Installed[cli]
		trial := trialOf(installed, version)
		counted := trial.Begun != nil
		trial.Begun = nil
		switch {
		case errors.As(failure, new(passing)):
			if counted {
				trial.Failures--
			}
		case errors.As(failure, new(doubt)):
			if !counted {
				trial.Failures++
			}
			hold = trial.Failures >= attempts
		default:
			hold = true
		}
		installed.Trial = &trial
		if hold {
			installed.Held = held(installed.Held, version)
		}
		if hold || trial.Failures == 0 {
			installed.Trial = nil
		}
		state.Installed[cli] = installed
		return nil
	})
	return hold, err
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
	lease   *os.File // shared with other Hosts until Done
}

// Use returns the version that a new process of a CLI should be started from.
func (i *Installs) Use(cli CLI) (*Use, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	unlock, err := i.lockUses(cli)
	if err != nil {
		return nil, err
	}
	defer unlock()
	installed, err := i.settledLocked(cli)
	if err != nil {
		return nil, err
	}
	if installed.Version == "" {
		return nil, fmt.Errorf("%s is not installed", cli)
	}
	lease, err := i.versionLock(cli, installed.Version, unix.LOCK_SH)
	if err != nil {
		return nil, err
	}
	return &Use{Version: installed.Version, cli: cli, from: i, lease: lease}, nil
}

// Completed says that a run was completed with this version. Until then only its check
// speaks for it, and the version that last completed a run is kept as well.
func (u *Use) Completed() error {
	state, err := u.from.Store.Read()
	if err != nil || state.Installed[u.cli].Worked == u.Version {
		return err
	}
	_, err = u.from.Store.Update(func(state *State) error {
		installed := state.Installed[u.cli]
		// A late success must not replace a newer successful release, even when
		// neither is current. A deliberate rollback may still prove the current one.
		// A held version is not one to go back to, so it gives way to any other and
		// takes no place itself.
		isHeld := func(version string) bool { return slices.Contains(installed.Held, version) }
		newer := installed.Worked == "" || isHeld(installed.Worked) || semver.Compare("v"+u.Version, "v"+installed.Worked) > 0
		if installed.Version == u.Version || newer && !isHeld(u.Version) {
			installed.Worked = u.Version
			state.Installed[u.cli] = installed
		}
		return nil
	})
	return err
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
		_ = u.lease.Close()
		start := u.Outdated() && !i.closed && i.jobs[u.cli] == nil
		if start {
			i.working.Add(1)
		}
		i.mu.Unlock()
		if start {
			// Hundreds of megabytes; the session need not wait for it.
			go func() {
				defer i.working.Done()
				// Its own folder, because several can do this at the same time.
				if err := i.prune(u.cli, i.Folders.staging(string(u.cli), "gone", rand.Text())); err != nil {
					slog.Warn("remove an old version", "cli", u.cli, "error", err)
				}
			}()
		}
	})
}

// prune removes all versions but the one in use, the one before, the last one that
// completed a run, and those that a process still runs from. It deletes them in old,
// which must be the caller's own, after giving up the locks: that can take long, and a
// new process need not wait for it.
func (i *Installs) prune(cli CLI, old string) error {
	i.mu.Lock()
	unlock, err := i.lockUses(cli)
	if err != nil {
		i.mu.Unlock()
		return err
	}
	state, err := i.Store.Read()
	if err != nil {
		unlock()
		i.mu.Unlock()
		return err
	}
	installed := state.Installed[cli]
	entries, err := os.ReadDir(i.Folders.Install(cli, ""))
	for _, entry := range entries {
		version := entry.Name()
		if !entry.IsDir() || version == installed.Version || version == installed.Previous || version == installed.Worked {
			continue
		}
		lease, lockErr := i.versionLock(cli, version, unix.LOCK_EX|unix.LOCK_NB)
		if errors.Is(lockErr, unix.EWOULDBLOCK) {
			continue // Another Host still has a process on this version.
		}
		if lockErr != nil {
			err = errors.Join(err, lockErr)
			continue
		}
		err = errors.Join(err, i.setAside(cli, version, old), lease.Close())
	}
	unlock()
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
// backup from a computer of another kind, it goes back to another one or to none, and
// then the next update installs it again.
func (i *Installs) settled(cli CLI) (Installed, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	unlock, err := i.lockUses(cli)
	if err != nil {
		return Installed{}, err
	}
	defer unlock()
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
	if installed.Version != "" && i.damaged(spec, installed.Version) {
		slog.Error("an installed agent is damaged", "cli", cli, "version", installed.Version)
		state, err = i.Store.Update(func(state *State) error {
			damaged := state.Installed[cli]
			if damaged.Version == "" || !i.damaged(spec, damaged.Version) {
				return nil // Another Host has put something else to use meanwhile.
			}
			damaged.Version, damaged.Previous = i.other(spec, damaged), ""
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

// damage means that a version can never run here as it is on the disk. A file that
// cannot be read at the moment is not damaged.
type damage struct{ error }

func (d damage) Unwrap() error { return d.error }

func (i *Installs) damaged(spec Spec, version string) bool {
	return errors.As(i.runnable(spec, version), new(damage))
}

func (i *Installs) runnable(spec Spec, version string) error {
	return runnable(spec, i.Folders.Install(spec.ID, version))
}

var machines = map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}

func runnable(spec Spec, folder string) error {
	program, err := spec.Program("", runtime.GOARCH)
	if err != nil {
		return err
	}
	missing := func(err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return damage{fmt.Errorf("the program is missing: %w", err)}
		}
		return err
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return missing(err)
	}
	defer root.Close()
	info, err := root.Stat(program) // follows no link that leads out
	if err != nil {
		return missing(err)
	}
	if !info.Mode().IsRegular() {
		return damage{fmt.Errorf("%s is not a program", program)}
	}
	// An owner's task can change modes, though not what is in the files.
	if mode := info.Mode().Perm(); mode&0o555 != 0o555 {
		if err := root.Chmod(program, mode|0o555); err != nil {
			return err
		}
	}
	file, err := root.Open(program)
	if err != nil {
		return missing(err)
	}
	defer file.Close()
	if binary, err := elf.NewFile(file); err == nil && binary.Machine != machines[runtime.GOARCH] {
		return damage{fmt.Errorf("%s is for another kind of computer (%s)", program, binary.Machine)}
	}
	return nil
}

func (i *Installs) enoughRoom(needed uint64) error {
	var disk unix.Statfs_t
	if err := unix.Statfs(i.Folders.staging(), &disk); err != nil {
		return passing{err}
	}
	if free := disk.Bavail * uint64(disk.Bsize); free < needed {
		return passing{fmt.Errorf("the disk is too full: %d MB are free and %d MB are needed", free>>20, needed>>20)}
	}
	return nil
}

// enoughRoomToWrite keeps a part of the disk free for everything else in Kami.
func (i *Installs) enoughRoomToWrite(size int64) error {
	return i.enoughRoom(i.timing.room/keptFree + uint64(size))
}

// passing is a failure that says nothing about the version: the network, the disk.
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
// on a busy computer, one that the kernel ended for its memory, a download that arrives
// whole and wrong, or a first version, which no other can be compared with.
type doubt struct{ error }

func (d doubt) Unwrap() error { return d.error }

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
