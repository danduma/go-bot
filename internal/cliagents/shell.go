package cliagents

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"kami/internal/cliagents/driver"
	"kami/internal/durablefs"
)

// Shell runs a CLI by hand on the account of the session, in folder, and returns its exit
// code. The Host starts it, because no task can open the folder of another account. The
// caller says what the session may use; its ID, Token and Version are chosen here.
func (a *Accounts) Shell(ctx context.Context, session Session, folder string, streams driver.Streams, arguments ...string) (code int, err error) {
	if !session.Account.Enabled {
		return 0, fmt.Errorf("the account %q is turned off", session.Account.Name)
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return 0, context.Canceled
	}
	a.working.Add(1)
	a.mu.Unlock()
	defer a.working.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(a.life, cancel)() // The Host ends.
	session.ID, session.Token = "shell-"+strings.ToLower(rand.Text()[:12]), rand.Text()
	defer func() { err = errors.Join(err, a.Environments.Remove(session.ID)) }()
	lease, err := a.Process(session)(ctx)
	if err != nil {
		return 0, err
	}
	defer lease.Done()
	code, err = driver.Run(ctx, lease.Environment, folder, streams, arguments...)
	if session.Account.SignedIn() {
		a.RunEnded(session.Account.ID)
	}
	return code, err
}

// Wrappers is the folder with a small program for each CLI, for shells. Each one runs its
// CLI on the first account that can work.
func (f Folders) Wrappers() string { return f.private("bin") }

// WriteWrappers makes the programs in Wrappers.
func (f Folders) WriteWrappers() error {
	if err := durablefs.EnsureDirectory(f.Wrappers()); err != nil {
		return err
	}
	for _, spec := range specs {
		path, script := filepath.Join(f.Wrappers(), string(spec.ID)), "#!/bin/sh\nexec kami agents shell --default "+string(spec.ID)+" -- \"$@\"\n"
		if data, err := os.ReadFile(path); err == nil && string(data) == script {
			continue
		}
		temporary := path + "." + rand.Text() // Two tasks can start at the same time.
		if err := errors.Join(os.WriteFile(temporary, []byte(script), 0o755), os.Chmod(temporary, 0o755), os.Rename(temporary, path)); err != nil {
			_ = os.Remove(temporary)
			return err
		}
	}
	return nil
}
