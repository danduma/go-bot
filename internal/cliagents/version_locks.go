package cliagents

import (
	"context"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
	"kami/internal/durablefs"
)

// Selecting a version and taking its lease must be atomic with pruning it. This
// short lock is separate from the installation lock: starting a task need not wait
// for a download. Lock files live outside versions and are never replaced.
func (i *Installs) lockUses(cli CLI) (func(), error) {
	folder := i.Folders.private("leases", string(cli))
	if err := durablefs.EnsureDirectory(folder); err != nil {
		return nil, err
	}
	return lockFile(context.Background(), filepath.Join(folder, "uses.lock"))
}

// A shared lock lasts for a process's Use. Pruning asks for an exclusive lock
// without waiting. The kernel releases leases if a Host exits unexpectedly.
func (i *Installs) versionLock(cli CLI, version string, how int) (*os.File, error) {
	file, err := os.OpenFile(i.Folders.private("leases", string(cli), "use-"+version+".lock"), os.O_CREATE|os.O_RDWR|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), how); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}
