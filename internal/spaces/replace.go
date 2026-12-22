package spaces

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"go-bot/internal/durablefs"
)

// PreviousSource is where Replace keeps the source that it replaced.
func (s *Store) PreviousSource(id string) string {
	return filepath.Join(s.appRoot, id, "previous-source")
}

// Replace gives an existing Space another source and build. Its title, JSON and
// uploads stay. A failure leaves the source and the published build as they were.
func (s *Store) Replace(ctx context.Context, id, project, app string) (Space, error) {
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	v, err := s.Get(ctx, id)
	if err != nil {
		return v, err
	}
	source, err := os.OpenRoot(project)
	if err != nil {
		return v, err
	}
	defer source.Close()
	parent := filepath.Join(s.appRoot, id)
	if err := durablefs.EnsureDirectory(parent); err != nil {
		return v, err
	}
	staging, err := os.MkdirTemp(parent, "source-")
	if err != nil {
		return v, err
	}
	defer os.RemoveAll(staging)
	next, replaced := filepath.Join(staging, "next"), filepath.Join(staging, "replaced")
	if err := copyApplication(ctx, source, next); err != nil {
		return v, err
	}
	current := filepath.Join(s.projectsRoot, id)
	hadSource := true
	if err := os.Rename(current, replaced); errors.Is(err, os.ErrNotExist) {
		hadSource = false
	} else if err != nil {
		return v, err
	}
	err = os.Rename(next, current)
	if err == nil {
		v, err = s.publishFiles(ctx, v, filepath.Dir(app), filepath.Base(app))
	}
	if err != nil {
		restore := os.RemoveAll(current)
		if hadSource && restore == nil {
			restore = os.Rename(replaced, current)
		}
		return v, errors.Join(err, restore)
	}
	if hadSource {
		if err := os.RemoveAll(s.PreviousSource(id)); err != nil {
			return v, err
		}
		if err := os.Rename(replaced, s.PreviousSource(id)); err != nil {
			return v, err
		}
	}
	return v, errors.Join(durablefs.SyncDirectory(s.projectsRoot), durablefs.SyncDirectory(parent))
}
