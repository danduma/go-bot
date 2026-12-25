package cliagents

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"kami/harness/permission"
	"kami/internal/cliagents/driver"
	"kami/internal/executor"
)

// onTrial is what a version may use while it is tried. docs/agents.md has what the
// real CLIs use; this is more than twice as much.
var onTrial = executor.Trial{Processes: 128, Memory: 1 << 30}

// bounded is the environment of a program that belongs to no account. It may read the
// system and folder, and write only in work. The rest of the data folder is closed to
// it, with the sign-ins and both homes. owner says with which rights it runs.
func (i *Installs) bounded(program, work, folder string, owner bool) driver.Environment {
	session := rand.Text()
	variables := variableList{}
	for _, name := range inherited {
		if value, found := os.LookupEnv(name); found {
			variables.set(name + "=" + value)
		}
	}
	trial := onTrial
	trial.Room = i.timing.room / keptFree
	// Not the PATH of a home, in which anybody may have put a program.
	variables.set("PATH=/usr/local/bin:/usr/bin:/bin", "HOME="+work, "TMPDIR="+work, "SHELL=/bin/bash", driver.SessionVariable+"="+session)
	return driver.Environment{
		Binary: program, Variables: variables, Private: work, Files: work, Programs: i.Programs,
		Access: executor.Access{Own: []string{work}, Read: []string{folder}, Hidden: []string{i.Folders.Root}, Owner: owner, Groups: groupsOf(session), Trial: &trial},
	}
}

// try starts a new version, which is where something from the internet runs for the
// first time. The version is blamed only if the one in use passes in its place: then
// it is not the computer, too much other work, or a change in Kami.
func (i *Installs) try(ctx context.Context, spec Spec, latest latest, inUse string, s staging) error {
	i.trying.Lock()
	defer i.trying.Unlock()
	if err := i.begin(spec.ID, latest.Version); err != nil {
		return passing{err}
	}
	err := i.passes(ctx, spec, s.new, latest.Version, s.work)
	if err == nil || ctx.Err() != nil || errors.As(err, new(passing)) {
		return err
	}
	if inUse == "" {
		return doubt{err}
	}
	if other := i.passes(ctx, spec, i.Folders.Install(spec.ID, inUse), inUse, s.work); other != nil {
		return passing{fmt.Errorf("%w; but version %s, which is in use, does not pass now either: %w", err, inUse, other)}
	}
	return err
}

// passes starts a version as it will be started later: with the owner's user, and with
// the one for channels if it can work for them. It has no account, so it is signed out.
func (i *Installs) passes(ctx context.Context, spec Spec, folder, version, work string) error {
	program, err := spec.Program(folder, runtime.GOARCH)
	if err != nil {
		return err
	}
	for _, owner := range []bool{true, false} {
		if !owner && spec.Terminals {
			continue
		}
		work, err := os.MkdirTemp(work, "try-")
		if err != nil {
			return passing{err}
		}
		env := i.bounded(program, work, folder, owner)
		variables := variableList(env.Variables)
		variables.set(spec.Variables...)
		if spec.Private != "" {
			variables.set(spec.Private + "=" + work)
		}
		if spec.ID == OpenCode {
			variables.set("OPENCODE_SERVER_PASSWORD=" + rand.Text())
		}
		env.Variables = variables
		err = i.step(ctx, env, "--version", func(ctx context.Context) error {
			output, err := runToEnd(ctx, env, work, "--version")
			if err == nil && !saysVersion(output, version) {
				err = fmt.Errorf("it says %q and was announced as %s", shortLine([]byte(output)), version)
			}
			return err
		})
		if err == nil {
			env.Arguments = spec.Arguments
			err = i.step(ctx, env, "the opening handshake", func(ctx context.Context) error { return i.checks[spec.ID](ctx, env) })
		}
		if err = errors.Join(err, passed(env.Access.CleanSharedMemory())); err != nil {
			return err
		}
	}
	return nil
}

func (i *Installs) step(ctx context.Context, env driver.Environment, name string, run func(context.Context) error) error {
	limited, cancel := context.WithTimeout(ctx, i.timing.check)
	defer cancel()
	err := run(limited)
	if err == nil {
		return nil
	}
	err = fmt.Errorf("%s failed: %w", name, err)
	if errors.As(err, new(permission.Failure)) {
		// It did not start. If nothing starts here, the version is not the reason.
		env.Binary, env.Arguments = "/bin/sh", nil
		if _, other := runToEnd(ctx, env, env.Files, "-c", "true"); other != nil {
			return passing{err}
		}
	}
	var exit driver.Exit
	ended := errors.As(err, &exit) && exit.Limit == "" && (exit.Signal == syscall.SIGKILL.String() || exit.Signal == syscall.SIGTERM.String())
	if limited.Err() != nil || ended {
		return doubt{err}
	}
	return err
}

// runToEnd runs a program and returns the last of what it printed. Nothing that it
// started goes on afterwards.
func runToEnd(ctx context.Context, env driver.Environment, folder string, arguments ...string) (string, error) {
	p, err := driver.Start(env, folder, arguments...)
	if err != nil {
		return "", err
	}
	_ = p.CloseInput()
	stop := context.AfterFunc(ctx, func() { _ = p.Stop(nil) })
	defer stop()
	var lines []string
	for {
		line, err := p.ReadLine()
		if len(line) > 0 {
			lines = append(lines[max(0, len(lines)-40):], shortLine(line))
		}
		if err != nil {
			break
		}
	}
	left := p.Stop(nil)
	exit := p.Exit()
	output := strings.Join(lines, "\n")
	if exit.Code != 0 || exit.Limit != "" {
		return output, errors.Join(exit, left)
	}
	return output, left
}

func shortLine(line []byte) string { return string(line[:min(len(line), 1000)]) }

// saysVersion reports whether a version is one of the words of what a program printed.
func saysVersion(output, version string) bool {
	words := strings.FieldsFunc(output, func(r rune) bool { return strings.ContainsRune(" \t\n\r,;:()\"'/", r) })
	return slices.ContainsFunc(words, func(word string) bool { return strings.TrimPrefix(strings.TrimSuffix(word, "."), "v") == version })
}
