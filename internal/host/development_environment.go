package host

import (
	"errors"
	"os"
	"path/filepath"

	"kami/internal/durablefs"
)

// A shared ancestor node_modules uses normal Node/bundler resolution for every
// nested Space project. Local project dependencies naturally take priority.
// The runtime never resolves or builds application imports itself.
func seedDevelopmentDependencies(root, modules string) error {
	if modules == "" {
		return nil
	}
	info, err := os.Stat(modules)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("development dependencies must be a directory")
	}
	if err = durablefs.EnsureDirectory(root); err != nil {
		return err
	}
	name := filepath.Join(root, "node_modules")
	if _, err = os.Lstat(name); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = os.Symlink(modules, name); err != nil {
		return err
	}
	return durablefs.SyncDirectory(root)
}
